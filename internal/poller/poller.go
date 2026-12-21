// SPDX-License-Identifier: AGPL-3.0-or-later

// Package poller keeps shows up to date: it fetches feeds when they are due,
// right away when Podping announces them, and stores what changed.
package poller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"phon/internal/feed"
	"phon/internal/podping"
	"phon/internal/store"
)

// Poller fetches feeds. Log lines carry the show id and host, never the URL.
type Poller struct {
	Store   *store.Store
	Fetcher *feed.Fetcher
	Log     *slog.Logger
	Workers int // concurrent fetches; 0 = 6

	// Changed is called with the users whose Inbox or Queue received episodes.
	Changed func(users ...int64)
	// Delivered is called for each episode delivered to a user.
	Delivered func(d store.Delivered)
	// NewEpisodes is called with a show and its newly stored episodes.
	NewEpisodes func(showID int64, episodeIDs []int64)

	kick     chan int64
	inFlight sync.Map // show id -> struct{}
	pinged   sync.Map // show id -> time of the last Podping-triggered fetch
	once     sync.Once
}

func (p *Poller) init() {
	p.once.Do(func() {
		p.kick = make(chan int64, 1024)
		if p.Workers <= 0 {
			p.Workers = 6
		}
		if p.Log == nil {
			p.Log = slog.Default()
		}
		if p.Fetcher == nil {
			p.Fetcher = &feed.Fetcher{}
		}
	})
}

// FetchNow asks for a show to be fetched as soon as a worker is free.
func (p *Poller) FetchNow(showID int64) {
	p.init()
	select {
	case p.kick <- showID:
	default: // the queue is full; the show is due and the next sweep picks it up
		p.Store.SetNextFetch(showID, time.Now())
	}
}

// Podping handles an announcement: the matching shows are fetched now.
func (p *Poller) Podping(ev podping.Event) {
	if ev.Reason != "" && ev.Reason != "update" && ev.Reason != "newIRI" {
		return // live items are out of scope
	}
	ids, err := p.Store.ShowIDsByPodpingKey(store.HashKey(podping.Key(ev.URL)))
	if err != nil {
		p.Log.Error("podping lookup", "err", err)
		return
	}
	// Hosts repeat announcements (about a third within 20 minutes), and a ping
	// does not promise new content: fetch once, ignore repeats for a minute.
	for _, id := range ids {
		if last, ok := p.pinged.Load(id); ok && time.Since(last.(time.Time)) < time.Minute {
			continue
		}
		p.pinged.Store(id, time.Now())
		p.FetchNow(id)
	}
}

// Run polls until ctx ends.
func (p *Poller) Run(ctx context.Context) {
	p.init()
	jobs := make(chan int64)
	var wg sync.WaitGroup
	for i := 0; i < p.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range jobs {
				p.FetchShow(ctx, id)
			}
		}()
	}
	defer func() { close(jobs); wg.Wait() }()
	send := func(id int64) bool {
		select {
		case jobs <- id:
			return true
		case <-ctx.Done():
			return false
		}
	}
	sweep := time.NewTicker(20 * time.Second)
	defer sweep.Stop()
	for first := true; ; first = false {
		if !first {
			select {
			case <-ctx.Done():
				return
			case id := <-p.kick:
				if !send(id) {
					return
				}
				continue
			case <-sweep.C:
			}
		}
		due, err := p.Store.DueShows(200)
		if err != nil {
			p.Log.Error("due shows", "err", err)
			continue
		}
		for _, d := range due {
			if !send(d.ID) {
				return
			}
		}
		if users, err := p.Store.WakeSnoozed(); err != nil {
			p.Log.Error("wake snoozed", "err", err)
		} else if len(users) > 0 && p.Changed != nil {
			p.Changed(users...)
		}
	}
}

// FetchShow fetches one show now and stores the result. A fetch already in
// progress for the show is not repeated.
func (p *Poller) FetchShow(ctx context.Context, id int64) error {
	p.init()
	if _, busy := p.inFlight.LoadOrStore(id, struct{}{}); busy {
		return nil
	}
	defer p.inFlight.Delete(id)

	sf, err := p.Store.ShowForFetch(id)
	if err != nil {
		return err
	}
	log := p.Log.With("show", id, "host", sf.Host)
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	res, err := p.Fetcher.Fetch(ctx, sf.URL, sf.ETag, sf.LastModified)
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			return err
		}
		msg := scrub(err, sf.URL)
		next := backoff(sf.FailCount + 1)
		var se *feed.StatusError
		if errors.As(err, &se) && se.Gone() {
			next = 7 * 24 * time.Hour
		}
		if res != nil && res.RetryAfter > next {
			next = min(res.RetryAfter, 24*time.Hour)
		}
		log.Warn("feed fetch failed", "err", msg, "failures", sf.FailCount+1, "retry_in", next.Round(time.Minute).String())
		return errors.Join(errors.New(msg), p.Store.FetchFailed(id, msg, time.Now().Add(jitter(next))))
	}
	if res.NotModified || (res.ContentHash != "" && res.ContentHash == sf.ContentHash && res.MovedTo == "") {
		// Nothing new: keep the pace this show had. A 304 can still come
		// through a permanent redirect: remember the new address now.
		if res.MovedTo != "" {
			if err := p.Store.MoveFeed(id, res.MovedTo); err != nil {
				log.Warn("following a feed's permanent redirect", "err", err)
			}
		}
		return p.Store.FetchUnchanged(id, time.Now().Add(jitter(p.unchangedInterval(id))))
	}
	u := Convert(res.Feed, sf.URL, sf.Private)
	u.ETag, u.LastModified, u.ContentHash, u.MovedTo = res.ETag, res.LastModified, res.ContentHash, res.MovedTo
	u.Next = time.Now().Add(jitter(Interval(res.Feed, time.Now())))
	out, err := p.Store.ApplyFetch(id, u)
	if err != nil {
		log.Error("storing feed", "err", err)
		p.Store.FetchFailed(id, "could not store the feed", time.Now().Add(jitter(backoff(sf.FailCount+1))))
		return err
	}
	if len(out.NewEpisodes) > 0 {
		log.Info("feed updated", "new", len(out.NewEpisodes), "delivered", len(out.Delivered))
		if p.NewEpisodes != nil {
			p.NewEpisodes(id, out.NewEpisodes)
		}
	}
	if len(out.Delivered) > 0 {
		seen := map[int64]bool{}
		var users []int64
		for _, d := range out.Delivered {
			if p.Delivered != nil {
				p.Delivered(d)
			}
			if !seen[d.UserID] {
				seen[d.UserID] = true
				users = append(users, d.UserID)
			}
		}
		if p.Changed != nil {
			p.Changed(users...)
		}
	}
	return nil
}

func (p *Poller) unchangedInterval(id int64) time.Duration {
	pc, err := p.Store.ShowPace(id)
	if err != nil {
		return time.Hour
	}
	return paceInterval(pc.LastEpisode, pc.UsesPodping, pc.Complete, pc.GapDays, time.Now())
}

// scrub makes an error safe to store and log: the feed URL may hold a token.
func scrub(err error, feedURL string) string {
	msg := err.Error()
	msg = strings.ReplaceAll(msg, feedURL, feed.Redact(feedURL))
	if u, e := url.Parse(feedURL); e == nil && u.RawQuery != "" {
		msg = strings.ReplaceAll(msg, u.RawQuery, "…")
	}
	msg = reURL.ReplaceAllStringFunc(msg, feed.Redact)
	if len(msg) > 300 {
		msg = strings.ToValidUTF8(msg[:300], "")
	}
	return msg
}

var reURL = regexp.MustCompile(`https?://[^\s"']+`)

func backoff(failures int) time.Duration {
	d := 15 * time.Minute
	for i := 1; i < failures && d < 24*time.Hour; i++ {
		d *= 2
	}
	return min(d, 24*time.Hour)
}

func jitter(d time.Duration) time.Duration {
	return d + time.Duration((rand.Float64()*0.2-0.1)*float64(d))
}

// Interval says how long to wait before polling a feed again: shows that
// published recently are checked often, dormant ones rarely, finished ones
// weekly. A feed that announces itself through Podping is polled only as a
// backstop.
func Interval(f *feed.Feed, now time.Time) time.Duration {
	var newest time.Time
	for _, it := range f.Items {
		if it.Published.After(newest) && !it.Published.After(now.Add(24*time.Hour)) {
			newest = it.Published
		}
	}
	complete := f.Complete || (f.UpdateFrequency != nil && f.UpdateFrequency.Complete)
	return paceInterval(newest, f.UsesPodping, complete, medianGapDays(f.Items, now), now)
}

// medianGapDays is the usual gap between a feed's 13 newest episodes, 0 when unknown.
func medianGapDays(items []feed.Item, now time.Time) float64 {
	var ts []time.Time
	for _, it := range items {
		if !it.Published.IsZero() && !it.Published.After(now.Add(24*time.Hour)) {
			ts = append(ts, it.Published)
		}
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].After(ts[j]) })
	if len(ts) > 13 {
		ts = ts[:13]
	}
	if len(ts) < 3 {
		return 0
	}
	gaps := make([]float64, 0, len(ts)-1)
	for i := 1; i < len(ts); i++ {
		gaps = append(gaps, ts[i-1].Sub(ts[i]).Hours()/24)
	}
	sort.Float64s(gaps)
	return gaps[len(gaps)/2]
}

// paceInterval: finished shows weekly, dormant ones daily (see
// store.ShowStatus), active ones by how recently they published.
func paceInterval(newest time.Time, usesPodping, complete bool, gapDays float64, now time.Time) time.Duration {
	if d := store.CheckInterval(store.ShowStatus(newest, gapDays, complete, now)); d > 0 {
		return d
	}
	age := now.Sub(newest)
	var d time.Duration
	switch {
	case newest.IsZero():
		d = 6 * time.Hour
	case age < 36*time.Hour:
		d = 30 * time.Minute // may publish again soon, or fix the episode
	case age < 14*24*time.Hour:
		d = 20 * time.Minute // an active show: the next episode is due
	case age < 60*24*time.Hour:
		d = time.Hour
	case age < 365*24*time.Hour:
		d = 4 * time.Hour
	default:
		d = 24 * time.Hour
	}
	if usesPodping && d < 3*time.Hour {
		d = 3 * time.Hour
	}
	return d
}

// ImportOPML subscribes a user to every feed in the outlines and returns how
// many were added and the titles that could not be.
func (p *Poller) ImportOPML(userID int64, outlines []feed.Outline) (added int, skipped []string, err error) {
	for _, o := range outlines {
		u, perr := url.Parse(strings.TrimSpace(o.FeedURL))
		if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			skipped = append(skipped, o.Title)
			continue
		}
		id, _, err := p.Store.EnsureShow(u.String())
		if err != nil {
			return added, skipped, fmt.Errorf("import: %w", err)
		}
		if err := p.Store.Subscribe(userID, id, true); err != nil {
			return added, skipped, fmt.Errorf("import: %w", err)
		}
		p.FetchNow(id)
		added++
	}
	return added, skipped, nil
}

// SPDX-License-Identifier: AGPL-3.0-or-later

// Package podping listens for Podping announcements ("this feed just
// changed") so the poller can refetch a feed within seconds instead of waiting
// for its next scheduled poll.
//
// # How Podping is consumed
//
// Podping (https://podping.org) has no push endpoint for readers. Hosts post
// to podping.cloud (or run their own writer), and the writer records the
// announcement on the Hive blockchain as a custom_json operation. Readers
// follow the chain. This package does that without a Hive node or any
// dependency: it polls public Hive JSON-RPC nodes over HTTPS with
//
//	block_api.get_block_range {starting_block_num, count}
//
// which returns up to 1000 whole blocks and, usefully, simply returns fewer
// (or zero) blocks when the range runs past the head. One request every block
// interval (3 s) is therefore enough in steady state, and the same call
// catches up after an outage. condenser_api.get_dynamic_global_properties is
// only used to find the head at start-up and after trouble, and
// condenser_api.get_following to load the list of accounts that podping.org
// authorises to announce (the accounts followed by the Hive account
// "podping"), the spam filter the official simple-watcher applies.
//
// Hive blocks are irreversible within a block or two (head and
// last-irreversible were equal on every sample taken while writing this), so
// head blocks are read directly. A block number is never emitted twice; a
// micro-fork can at worst lose one block of announcements, which polling
// covers.
//
// # Payload versions seen on chain
//
// All are JSON inside the custom_json "json" string. Listed oldest first with
// the first block each was observed in; every one has a fixture in testdata.
//
//	id "podping"   {"url": "…"}                                    May 2021, block 53652083
//	id "podping"   {"v": 2, "num_urls": 1, "r": 1, "urls": […]}      Jun 2021, block 54924977
//	id "podping"   {"version": "0.2", "num_urls": 1, "url": "…"}
//	               (or "urls": […]; in the schema, not found on chain)
//	id "podping"   {"version": "0.3", "num_urls": 1,
//	                "reason": "feed_update", "urls": […]}            Jun 2021, block 55195915
//	id "pp_<medium>_<reason>"
//	               {"version": "1.0", "medium": "podcast",
//	                "reason": "update", "iris": […]}                 Mar 2022, block 65148905
//	id "pp_<medium>_<reason>"
//	               {"version": "1.1", …same…, "timestampNs": …,
//	                "sessionId": …}                                  Dec 2022 to today
//
// The schema is github.com/Podcastindex-org/podping-schemas. timestampNs and
// sessionId are unsigned 64-bit and overflow int64; they are not decoded.
//
// Reasons in use: update, live, liveEnd (newIRI is specified but rare). Media:
// podcast, music, video, film, audiobook, newsletter, blog, publisher, course,
// each optionally suffixed "L" for a list. Ids that are not announcements and
// are ignored: pp_startup and podping-startup (writer boot messages), pplt_…
// and podping-livetest… (test traffic).
package podping

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"time"
)

// Event is one feed announced in one block.
type Event struct {
	URL     string    // the feed URL (IRI) as announced, with surrounding space trimmed
	Reason  string    // "update", "live", "liveEnd", "newIRI"
	Medium  string    // "podcast", "music", "video", ...
	Account string    // Hive account that posted the announcement, e.g. "podping.aaa"
	Block   int64     // block number
	Time    time.Time // block time (UTC); blocks are 3 s apart
}

// DefaultNodes are public Hive API nodes that served block_api.get_block_range
// and condenser_api.get_following without a key when this was written
// (December 2026). They are tried in order.
var DefaultNodes = []string{
	"https://api.hive.blog",
	"https://api.deathwing.me",
	"https://api.openhive.network",
	"https://api.syncad.com",
	"https://rpc.mahdiyari.info",
	"https://techcoderx.com",
	"https://api.c0ff33a.uk",
}

// TrustAccount is the Hive account whose "following" list is the set of
// accounts podping.org authorises to announce.
const TrustAccount = "podping"

const (
	blockInterval     = 3 * time.Second
	defaultMaxCatchUp = 30 * time.Minute
	defaultBatch      = 100 // blocks per request while catching up; about 1 MB of JSON
	maxBatch          = 1000
)

// Listener follows the Hive chain and reports Podping announcements.
// The zero value is ready to use.
type Listener struct {
	Nodes  []string     // API endpoints, tried in order with failover; nil = DefaultNodes
	Client *http.Client // nil = a client with a 30 s timeout
	Log    *slog.Logger // nil = slog.Default()
	Start  int64        // block to start from (typically the persisted cursor + 1); 0 = current head

	// OnBlock, if set, is called after a block is fully processed (all its
	// events emitted), so the caller can persist n and pass n+1 as Start next
	// time.
	OnBlock func(n int64)

	// MaxCatchUp caps how far behind the head the listener will resume from.
	// When the gap is larger it logs the gap and jumps to the head, because
	// polling covers anything that old. 0 = 30 minutes.
	MaxCatchUp time.Duration

	// AllowAnyAccount disables the authorised-poster check. By default only
	// announcements posted by accounts followed by TrustAccount are emitted;
	// the list is loaded at start and refreshed hourly. Until a first load
	// succeeds every announcement is emitted (fail open).
	AllowAnyAccount bool

	// Tuning knobs, zero = default. Unexported: tests shorten them.
	pollInterval time.Duration // steady-state wait between polls (blockInterval)
	minInterval  time.Duration // minimum gap between two requests to one node (1 s)
	backoffBase  time.Duration // first retry delay for a failing node (1 s)
	backoffMax   time.Duration // retry delay ceiling (1 min)
	stallAfter   time.Duration // no new block for this long = node is stuck (45 s)
	trustEvery   time.Duration // allow-list refresh period (1 h)
	batch        int           // blocks per request while catching up (100)
}

func (l *Listener) defaults() {
	if len(l.Nodes) == 0 {
		l.Nodes = DefaultNodes
	}
	if l.Client == nil {
		l.Client = &http.Client{Timeout: 30 * time.Second}
	}
	if l.Log == nil {
		l.Log = slog.Default()
	}
	if l.MaxCatchUp <= 0 {
		l.MaxCatchUp = defaultMaxCatchUp
	}
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&l.pollInterval, blockInterval)
	def(&l.minInterval, time.Second)
	def(&l.backoffBase, time.Second)
	def(&l.backoffMax, time.Minute)
	def(&l.stallAfter, 45*time.Second)
	def(&l.trustEvery, time.Hour)
	if l.batch <= 0 || l.batch > maxBatch {
		l.batch = defaultBatch
	}
}

// Run streams events until ctx is cancelled, then returns ctx.Err(). It never
// returns on a transient error: it backs off, fails over to the next node, and
// resumes from the last processed block.
//
// emit is called synchronously, in chain order, once per distinct feed URL per
// block. It should return quickly (hand off to a channel or queue): while it
// runs, no further blocks are read. The same feed is routinely announced
// again in later blocks; de-duplicating across blocks is the caller's job.
func (l *Listener) Run(ctx context.Context, emit func(Event)) error {
	ll := *l // private copy so defaults do not race with the caller's struct
	l = &ll
	l.defaults()
	p := newPool(l)

	var (
		next         = l.Start // next block number to fetch; <= 0 until the head is known
		needHead     = true    // check our position against the head before fetching
		lastProgress = time.Now()
		prevID       string // id of the last processed block, for fork detection
		trusted      map[string]bool
		trustNext    time.Time
	)
	maxBehind := int64(l.MaxCatchUp / blockInterval)

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		if !l.AllowAnyAccount && !time.Now().Before(trustNext) {
			// A few attempts, so one dead node does not leave the filter off.
			var accts map[string]bool
			var err error
			for range min(len(p.nodes), 3) {
				if accts, err = p.following(ctx, TrustAccount); err == nil || ctx.Err() != nil {
					break
				}
			}
			switch {
			case err != nil && ctx.Err() != nil:
				return ctx.Err()
			case err != nil || len(accts) == 0:
				// Not fatal: keep the previous list (or keep failing open).
				l.Log.Warn("podping: loading authorised accounts failed", "err", err, "have", len(trusted))
				trustNext = time.Now().Add(l.trustEvery / 12)
			default:
				trusted = accts
				trustNext = time.Now().Add(l.trustEvery)
				l.Log.Debug("podping: authorised accounts loaded", "count", len(trusted))
			}
		}

		if needHead {
			head, err := p.head(ctx)
			if err != nil {
				continue // the pool has already backed off and failed over
			}
			switch {
			case next <= 0:
				next = head
				l.Log.Info("podping: starting at head", "block", head)
			case head-next+1 > maxBehind:
				l.Log.Warn("podping: too far behind, skipping to head",
					"from", next, "head", head, "skipped_blocks", head-next,
					"skipped", time.Duration(head-next)*blockInterval)
				next, prevID = head, ""
			case next > head+maxBehind:
				// A cursor from the future: wrong chain or corrupt state.
				l.Log.Warn("podping: start block is beyond the head, using head", "start", next, "head", head)
				next, prevID = head, ""
			case head-next >= int64(l.batch):
				l.Log.Info("podping: catching up", "from", next, "head", head, "blocks", head-next+1)
			}
			needHead = false
			lastProgress = time.Now()
		}

		node, blocks, err := p.blocks(ctx, next, l.batch)
		if err != nil {
			needHead = true
			continue
		}

		var lastTime time.Time
		for i := range blocks {
			b := &blocks[i]
			n, t, err := b.header()
			if err == nil && n != next {
				err = errors.New("block out of sequence")
			}
			if err != nil {
				// Do not trust the rest of this response; ask another node.
				p.fail(node, err, 0)
				l.Log.Warn("podping: bad block in response", "node", node.url, "want", next, "got", n, "err", err)
				needHead = true
				break
			}
			if prevID != "" && b.Previous != "" && b.Previous != prevID {
				l.Log.Warn("podping: chain fork detected, continuing on the new branch", "block", n)
			}
			for _, ev := range b.events(n, t) {
				if trusted != nil && !trusted[ev.Account] {
					l.Log.Debug("podping: ignoring announcement from unauthorised account", "account", ev.Account, "block", n)
					continue
				}
				emit(ev)
			}
			if l.OnBlock != nil {
				l.OnBlock(n)
			}
			prevID, lastTime = b.BlockID, t
			next = n + 1
			lastProgress = time.Now()
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		if needHead {
			continue
		}

		switch {
		case len(blocks) >= l.batch:
			// Behind: fetch again straight away (the pool still spaces
			// requests), re-checking the head so the catch-up cap holds.
			needHead = true
			continue
		case len(blocks) == 0 && time.Since(lastProgress) > l.stallAfter:
			// The chain makes a block every 3 s; this node has stopped following it.
			p.fail(node, errors.New("no new block"), 0)
			l.Log.Warn("podping: node stalled, failing over", "node", node.url, "block", next, "for", time.Since(lastProgress).Round(time.Second))
			needHead = true
			continue
		}

		// Up to date. The next block is due one interval after the last one;
		// ask shortly after that rather than on a fixed phase, which keeps the
		// delay low at one request per block.
		wait := l.pollInterval / 2
		if !lastTime.IsZero() {
			wait = time.Until(lastTime.Add(blockInterval + 700*time.Millisecond))
		}
		wait = min(max(wait, l.minInterval), l.pollInterval)
		if err := sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// sleep waits for d or until ctx is done.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// backoff returns the delay before retrying a node that has failed n times in
// a row: exponential from base up to ceil, with the upper half randomised.
func backoff(n int, base, ceil time.Duration) time.Duration {
	d := base
	for i := 1; i < n && d < ceil; i++ {
		d *= 2
	}
	d = min(d, ceil)
	return d/2 + rand.N(d/2+1)
}

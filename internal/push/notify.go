// SPDX-License-Identifier: AGPL-3.0-or-later

package push

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"phon/internal/store"
)

// Notifier turns newly delivered episodes into notifications: one per user,
// grouping everything that arrives within a short window, and only for shows
// the user wants to hear about.
type Notifier struct {
	Store  *store.Store
	Sender *Sender // Web Push; nil = none
	APNs   *APNs   // the native app, with this server's own key; nil = none
	Relay  *Relay  // the native app through the push relay, when APNs is nil
	Log    *slog.Logger
	Window time.Duration // how long to collect before sending; 0 = 20 s
	// SilentEvery is the least time between two silent change pushes to a
	// user's native devices; 0 = 3 minutes.
	SilentEvery time.Duration

	mu      sync.Mutex
	pending map[int64][]int64 // user -> episode ids
	silent  map[int64]*silentState
}

type silentState struct {
	last      time.Time
	scheduled bool
}

func (n *Notifier) enabled() bool { return n != nil && (n.Sender != nil || n.native()) }

// native reports whether the native app can be reached (own key or relay).
func (n *Notifier) native() bool { return n != nil && (n.APNs != nil || n.Relay != nil) }

// Message is the JSON the service worker receives.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`             // opened when the notification is tapped
	Tag   string `json:"tag"`             // same tag = replaces the one on screen
	Icon  string `json:"icon,omitempty"`  // artwork
	Badge *int   `json:"badge,omitempty"` // app-icon count; unset (no unread counts on the icon)
	// For the native app (APNs payload): the episode to open, the thread that
	// groups notifications (one per show, or "inbox"), and artwork to attach.
	EpisodeID int64  `json:"episode_id,omitempty"`
	Thread    string `json:"-"`
	Image     string `json:"-"`
	// Kind for the relay payload: "test"; empty = episode or episodes.
	Kind string `json:"-"`
}

// NewEpisode records that an episode reached a user's Inbox or Queue.
func (n *Notifier) NewEpisode(userID, episodeID int64) {
	if !n.enabled() {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.pending == nil {
		n.pending = map[int64][]int64{}
	}
	first := len(n.pending[userID]) == 0
	n.pending[userID] = append(n.pending[userID], episodeID)
	if first {
		w := n.Window
		if w <= 0 {
			w = 20 * time.Second
		}
		time.AfterFunc(w, func() { n.flush(userID) })
	}
}

func (n *Notifier) flush(userID int64) {
	n.mu.Lock()
	ids := n.pending[userID]
	delete(n.pending, userID)
	n.mu.Unlock()

	subs, _ := n.Store.PushSubscriptions(userID)
	devs, _ := n.Store.APNsDevices(userID)
	if len(subs) == 0 && len(devs) == 0 {
		return
	}
	var eps []store.Episode
	notify := map[int64]bool{}
	for _, id := range ids {
		e, err := n.Store.EpisodeFor(userID, id)
		if err != nil {
			continue
		}
		want, known := notify[e.ShowID]
		if !known {
			sh, err := n.Store.SubscribedShow(userID, e.ShowID)
			want = err == nil && sh.Notify
			notify[e.ShowID] = want
		}
		if want {
			eps = append(eps, e)
		}
	}
	if len(eps) == 0 {
		return
	}
	msg := Compose(eps) // no badge: no unread counts on the app icon
	n.Send(context.Background(), userID, msg)
}

// Compose words a notification for one or several new episodes.
func Compose(eps []store.Episode) Message {
	if len(eps) == 1 {
		e := eps[0]
		return Message{Title: e.ShowTitle, Body: e.Title, URL: fmt.Sprintf("/episode/%d", e.ID), Tag: fmt.Sprintf("episode-%d", e.ID),
			Icon: fmt.Sprintf("/api/art/episode/%d?s=192", e.ID), EpisodeID: e.ID,
			Thread: fmt.Sprintf("show-%d", e.ShowID), Image: fmt.Sprintf("/api/art/episode/%d?s=384", e.ID)}
	}
	shows, seen := "", map[string]bool{}
	count := 0
	for _, e := range eps {
		if seen[e.ShowTitle] {
			continue
		}
		seen[e.ShowTitle] = true
		if count++; count > 3 {
			continue
		}
		if shows != "" {
			shows += ", "
		}
		shows += e.ShowTitle
	}
	if count > 3 {
		shows += fmt.Sprintf(" and %d more", count-3)
	}
	return Message{Title: fmt.Sprintf("%d new episodes", len(eps)), Body: shows, URL: "/inbox", Tag: "inbox", Thread: "inbox"}
}

// Send delivers a message to every device of a user (Web Push and the
// native app) and forgets devices whose subscription has gone.
func (n *Notifier) Send(ctx context.Context, userID int64, msg Message) (delivered int) {
	if !n.enabled() {
		return 0
	}
	// Titles come from feeds, uncapped; a push payload holds about 4 KB.
	msg.Title, msg.Body = clip(msg.Title, 200), clip(msg.Body, 600)
	if n.Sender != nil {
		subs, _ := n.Store.PushSubscriptions(userID)
		payload, _ := json.Marshal(msg)
		for _, sub := range subs {
			ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			res, err := n.Sender.Send(ctx, sub.Endpoint, sub.P256dh, sub.Auth, payload, Options{Topic: msg.Tag})
			cancel()
			if err != nil && n.Log != nil {
				n.Log.Warn("push not delivered", "user", userID, "device", sub.ID, "err", err)
			}
			n.Store.PushResult(sub.ID, res.OK, res.Gone)
			if res.OK {
				delivered++
			}
		}
	}
	switch {
	case n.APNs != nil:
		delivered += n.sendAPNs(ctx, userID, APNsRequest{Payload: AlertPayload(msg), CollapseID: msg.Tag})
	case n.Relay != nil:
		delivered += n.Relay.send(ctx, userID, nativeMsg{alert: &msg})
	}
	return delivered
}

func (n *Notifier) sendAPNs(ctx context.Context, userID int64, req APNsRequest) (delivered int) {
	devs, err := n.Store.APNsDevices(userID)
	if err != nil {
		return 0
	}
	for _, d := range devs {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		res, err := n.APNs.Send(ctx, d.Environment, d.Token, req)
		cancel()
		if err != nil && n.Log != nil {
			n.Log.Warn("apns not delivered", "user", userID, "device", d.ID, "err", err, "background", req.Background)
		}
		n.Store.APNsResult(d.ID, res.OK, res.Gone)
		if res.OK {
			delivered++
		}
	}
	return delivered
}

// Changed sends a silent push to the users' native devices so they sync in
// the background: the same moments the SSE hub fires "change", at most one
// every SilentEvery per user (a change in between is sent at the end of it).
func (n *Notifier) Changed(userIDs ...int64) {
	if !n.native() {
		return
	}
	every := n.SilentEvery
	if every <= 0 {
		every = 3 * time.Minute
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.silent == nil {
		n.silent = map[int64]*silentState{}
	}
	now := time.Now()
	for _, id := range userIDs {
		st := n.silent[id]
		if st == nil {
			st = &silentState{}
			n.silent[id] = st
		}
		if st.scheduled {
			continue
		}
		wait := every - now.Sub(st.last)
		if wait < 0 {
			wait = 0
		}
		st.scheduled = true
		uid := id
		time.AfterFunc(wait, func() {
			n.mu.Lock()
			st.scheduled, st.last = false, time.Now()
			n.mu.Unlock()
			if n.APNs != nil {
				n.sendAPNs(context.Background(), uid, APNsRequest{Payload: SilentPayload, Background: true, Expiration: time.Now().Add(time.Hour)})
			} else {
				n.Relay.send(context.Background(), uid, nativeMsg{expiration: time.Now().Add(time.Hour)})
			}
		})
	}
}

// EdgeOffer tells a user's native devices about an edge job they could
// take: a silent push with {"phon": {"job_offer": "<id>"}} (and the same under "wilco" for apps from before the rename). The app
// leases it if it can run it; others ignore it.
func (n *Notifier) EdgeOffer(userID, jobID int64) {
	switch {
	case n == nil:
	case n.APNs != nil:
		payload := []byte(fmt.Sprintf(`{"aps":{"content-available":1},"phon":{"job_offer":"%d"},"wilco":{"job_offer":"%d"}}`, jobID, jobID))
		go n.sendAPNs(context.Background(), userID, APNsRequest{Payload: payload, Background: true, Expiration: time.Now().Add(2 * time.Hour)})
	case n.Relay != nil:
		go n.Relay.send(context.Background(), userID, nativeMsg{job: fmt.Sprint(jobID), expiration: time.Now().Add(2 * time.Hour)})
	}
}

// clip shortens s to at most n runes, with an ellipsis.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

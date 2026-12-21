// SPDX-License-Identifier: AGPL-3.0-or-later

// Package appreview keeps the App Review demo account: a user called
// "appreview" subscribed to a handful of well-known public shows, with a few
// episodes queued and their audio prepared, small limits of its own, and put
// back into that state every night. Apple's reviewers sign in to it with an
// access code (see docs/api.md, "Access codes").
//
// It is opt-in: nothing happens until an admin sets the account up
// (POST /api/admin/appreview), and an admin who deletes the account turns
// it off again.
package appreview

import (
	"log/slog"
	"phon/internal/envx"
	"strings"
	"sync"
	"time"

	"phon/internal/store"
)

// Name is the demo account's name: the username reviewers type.
const Name = "appreview"

// Limits of the demo account.
const (
	StorageBytes  = 2 << 30   // 2 GiB of server audio
	AIMonthMicros = 1_000_000 // US$1 of AI per month
)

// Feeds are the public shows the demo account follows. Override with
// PHON_APPREVIEW_FEEDS (comma-separated feed URLs). Public feeds only:
// never a feed with a member token in it.
var Feeds = []string{
	"https://feeds.simplecast.com/BqbsxVfO",    // 99% Invisible
	"https://feeds.simplecast.com/EmVW7VGp",    // Radiolab
	"https://feeds.npr.org/510289/podcast.xml", // Planet Money
	"https://feeds.npr.org/510318/podcast.xml", // Up First
	"https://changelog.com/podcast/feed",       // The Changelog
}

// ResetHourUTC is the hour after which the nightly reset runs.
const ResetHourUTC = 4

const resetDayKey = "appreview.reset_day"

// Manager runs setup and resets.
type Manager struct {
	Store *store.Store
	Log   *slog.Logger
	// FetchNow asks the poller to fetch a show right away.
	FetchNow func(showID int64)
	// Queued prepares an episode's audio, as when a user queues it.
	Queued func(userID, episodeID int64)
	// Changed tells the user's devices to sync.
	Changed func(userIDs ...int64)

	mu sync.Mutex
}

// Result is what Setup and Reset report.
type Result struct {
	UserID int64  `json:"user_id"`
	Name   string `json:"name"`
	store.DemoReset
}

func feeds() []string {
	if v := strings.TrimSpace(envx.Get("PHON_APPREVIEW_FEEDS")); v != "" {
		var out []string
		for _, f := range strings.Split(v, ",") {
			if f = strings.TrimSpace(f); f != "" {
				out = append(out, f)
			}
		}
		return out
	}
	return Feeds
}

// Setup creates the demo account if there is none, sets its limits and
// resets it.
func (m *Manager) Setup() (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, err := m.Store.DemoUser()
	if err != nil {
		return Result{}, err
	}
	if id == 0 {
		if id, err = m.Store.CreateUser(Name, false); err != nil {
			return Result{}, err
		}
		if err := m.Store.SetDemoUser(id); err != nil {
			return Result{}, err
		}
		m.Log.Info("appreview: demo account created", "user", id)
	}
	if err := m.Store.SetUserLimits(id, StorageBytes, AIMonthMicros); err != nil {
		return Result{}, err
	}
	return m.reset(id, time.Now())
}

// IsDemo reports whether userID is the demo account.
func (m *Manager) IsDemo(userID int64) bool {
	id, err := m.Store.DemoUser()
	return err == nil && id != 0 && id == userID
}

// Reset puts the demo account back into its starting state. ErrNotFound
// when there is no demo account.
func (m *Manager) Reset() (Result, error) { return m.resetAt(time.Now()) }

func (m *Manager) resetAt(now time.Time) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, err := m.Store.DemoUser()
	if err != nil {
		return Result{}, err
	}
	if id == 0 {
		return Result{}, store.ErrNotFound
	}
	return m.reset(id, now)
}

func (m *Manager) reset(id int64, now time.Time) (Result, error) {
	var shows []int64
	for _, f := range feeds() {
		show, created, err := m.Store.EnsureShow(f)
		if err != nil {
			return Result{}, err
		}
		if created && m.FetchNow != nil {
			m.FetchNow(show)
		}
		shows = append(shows, show)
	}
	r, err := m.Store.ResetDemoUser(id, shows)
	if err != nil {
		return Result{}, err
	}
	if m.Queued != nil {
		for _, ep := range r.Queued {
			m.Queued(id, ep)
		}
	}
	if m.Changed != nil {
		m.Changed(id)
	}
	// A show without episodes yet (just added) is caught by the next
	// housekeeping run instead of waiting a day.
	day := now.UTC().Format("2006-01-02")
	if r.Unfetched > 0 {
		day = ""
	}
	if err := m.Store.SetKV(resetDayKey, day); err != nil {
		return Result{}, err
	}
	m.Log.Info("appreview: demo account reset", "user", id, "shows", r.Shows, "queued", len(r.Queued), "unfetched", r.Unfetched)
	return Result{UserID: id, Name: Name, DemoReset: r}, nil
}

// ResetIfDue resets the demo account once a day, after ResetHourUTC, and
// again at the next call while one of its shows had no episodes yet. It does
// nothing when there is no demo account. Call it from housekeeping.
func (m *Manager) ResetIfDue(now time.Time) {
	id, err := m.Store.DemoUser()
	if err != nil || id == 0 {
		return
	}
	now = now.UTC()
	last, _ := m.Store.GetKV(resetDayKey)
	today := now.Format("2006-01-02")
	if last == today || (last != "" && now.Hour() < ResetHourUTC) {
		return
	}
	if _, err := m.resetAt(now); err != nil {
		m.Log.Error("appreview: reset", "err", err)
	}
}

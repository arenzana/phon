// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"fmt"
	"testing"
	"time"
)

func TestLevelFor(t *testing.T) {
	cases := []struct {
		mode  string
		share float64
		n     int
		want  int
	}{
		{PrepareAuto, 0.9, 10, LevelAlways},
		{PrepareAuto, 0.8, 4, LevelAlways},
		{PrepareAuto, 0.6, 10, LevelUsually},
		{PrepareAuto, 0.4, 10, LevelNone},
		{PrepareAuto, 1, 3, LevelNone}, // too few episodes to judge
		{PrepareAlways, 0, 0, LevelAlways},
		{PrepareNever, 1, 10, LevelNone},
	}
	for _, c := range cases {
		if got := LevelFor(c.mode, c.share, c.n); got != c.want {
			t.Errorf("LevelFor(%s, %.1f, %d) = %d, want %d", c.mode, c.share, c.n, got, c.want)
		}
	}
}

func TestPlayShareAndPrepare(t *testing.T) {
	s := testStore(t)
	uid, err := s.CreateUser("A", false)
	must(t, err)
	show, _, err := s.EnsureShow("https://feeds.example/show")
	must(t, err)
	must(t, s.Subscribe(uid, show, false))
	now := s.Now()
	// 12 episodes, newest first by publication; states from newest to oldest.
	states := []string{"none", "played", "queued", "played", "dismissed", "played", "inbox", "played", "played", "played", "dismissed", "dismissed"}
	var ids []int64
	for i, st := range states {
		at := now.Add(-time.Duration(i+1) * 7 * 24 * time.Hour)
		res, err := s.db.Exec(`INSERT INTO episodes (show_id, guid, title, published_at, first_seen_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			show, fmt.Sprintf("g%d", i), fmt.Sprintf("E%d", i), at.UnixMilli(), at.UnixMilli(), at.UnixMilli())
		must(t, err)
		id, _ := res.LastInsertId()
		ids = append(ids, id)
		if st != "none" {
			_, err = s.db.Exec(`INSERT INTO user_episodes (user_id, episode_id, state, state_at) VALUES (?, ?, ?, ?)`, uid, id, st, at.UnixMilli())
			must(t, err)
		}
	}
	// A brand-new episode in the Inbox, untouched for a day: not counted yet.
	fresh := now.Add(-24 * time.Hour).UnixMilli()
	res, err := s.db.Exec(`INSERT INTO episodes (show_id, guid, title, published_at, first_seen_at, updated_at) VALUES (?, 'new', 'New', ?, ?, ?)`, show, now.UnixMilli(), fresh, fresh)
	must(t, err)
	newID, _ := res.LastInsertId()
	_, err = s.db.Exec(`INSERT INTO user_episodes (user_id, episode_id, state, state_at) VALUES (?, ?, 'inbox', ?)`, uid, newID, fresh)
	must(t, err)

	// Delivered, newest first: played queued played dismissed played inbox played played played dismissed
	// (the episode with no row was never delivered). 7 of 10 engaged, newer ones weigh more.
	share, n, err := s.PlayShare(uid, show, newID)
	must(t, err)
	if n != 10 || share < 0.65 || share > 0.85 {
		t.Fatalf("share %.2f over %d episodes", share, n)
	}
	lvl, err := s.PrepareLevel(uid, newID)
	must(t, err)
	if want := LevelFor(PrepareAuto, share, n); lvl != want {
		t.Fatalf("level %d, want %d", lvl, want)
	}

	// The show setting wins over the learned share.
	never := PrepareNever
	must(t, s.UpdateSubscription(uid, show, SubscriptionPatch{Prepare: &never}))
	if lvl, _ := s.PrepareLevel(uid, newID); lvl != LevelNone {
		t.Fatalf("never: level %d", lvl)
	}
	bad := "sometimes"
	if err := s.UpdateSubscription(uid, show, SubscriptionPatch{Prepare: &bad}); err == nil {
		t.Fatal("unknown prepare mode accepted")
	}
	sh, err := s.SubscribedShow(uid, show)
	must(t, err)
	if sh.Prepare != PrepareNever || sh.PlayShare == nil {
		t.Fatalf("show: prepare %q, play share %v", sh.Prepare, sh.PlayShare)
	}

	// AI is wanted for a queued episode, and for one prepared in full only while prefetching is allowed.
	if ok, _ := s.AIWanted(newID, true); ok {
		t.Fatal("untouched inbox episode wanted")
	}
	must(t, s.SetPrepared(uid, newID, LevelAlways))
	if ok, _ := s.AIWanted(newID, true); !ok {
		t.Fatal("prepared episode not wanted")
	}
	if ok, _ := s.AIWanted(newID, false); ok {
		t.Fatal("prepared episode wanted with prefetch off")
	}
	if ok, _ := s.AIWanted(ids[2], false); !ok {
		t.Fatal("queued episode not wanted")
	}
}

func TestAIHours(t *testing.T) {
	s := testStore(t)
	uid, err := s.CreateUser("A", false)
	must(t, err)
	quiet, _, _ := s.EnsureShow("https://feeds.example/quiet")
	always, _, _ := s.EnsureShow("https://feeds.example/always")
	must(t, s.Subscribe(uid, quiet, false))
	must(t, s.Subscribe(uid, always, false))
	now := s.Now()
	add := func(show int64, guid string, ago time.Duration, mins float64) int64 {
		at := now.Add(-ago).UnixMilli()
		res, err := s.db.Exec(`INSERT INTO episodes (show_id, guid, title, published_at, first_seen_at, updated_at, duration) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			show, guid, guid, at, at, at, mins*60)
		must(t, err)
		id, _ := res.LastInsertId()
		return id
	}
	day := 24 * time.Hour
	played := add(quiet, "played", 3*day, 60)
	add(quiet, "untouched", 2*day, 600) // new audio nobody wants: no AI
	old := add(quiet, "old", 90*day, 600)
	recent := add(always, "new", day, 30)
	add(always, "older", 60*day, 600) // before the window
	_, err = s.db.Exec(`INSERT INTO user_episodes (user_id, episode_id, state, played_at, state_at) VALUES (?, ?, 'played', ?, ?)`, uid, played, now.UnixMilli(), now.UnixMilli())
	must(t, err)
	// An old episode queued today counts too.
	_, err = s.db.Exec(`INSERT INTO user_episodes (user_id, episode_id, state, state_at) VALUES (?, ?, 'queued', ?)`, uid, old, now.UnixMilli())
	must(t, err)
	_ = recent

	h, err := s.AIHours(30)
	must(t, err)
	if h != 11 { // 1 h played + 10 h queued
		t.Fatalf("without Always: %.2f h", h)
	}
	a := PrepareAlways
	must(t, s.UpdateSubscription(uid, always, SubscriptionPatch{Prepare: &a}))
	if h, _ = s.AIHours(30); h != 11.5 {
		t.Fatalf("with Always: %.2f h", h)
	}
}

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

// A new follower (no history) gets every delivered episode downloaded and
// analysed; someone the learner knows skips the show gets only its newest;
// Never gets nothing.
func TestPrepareAhead(t *testing.T) {
	s := testStore(t)
	show, _, err := s.EnsureShow("https://feeds.example/ahead")
	must(t, err)
	now := s.Now()
	addEp := func(guid string, ago time.Duration) int64 {
		at := now.Add(-ago).UnixMilli()
		res, err := s.db.Exec(`INSERT INTO episodes (show_id, guid, title, published_at, first_seen_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			show, guid, guid, at, at, at)
		must(t, err)
		id, _ := res.LastInsertId()
		return id
	}
	setState := func(uid, ep int64, state string, ago time.Duration) {
		at := now.Add(-ago).UnixMilli()
		_, err := s.db.Exec(`INSERT INTO user_episodes (user_id, episode_id, state, state_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (user_id, episode_id) DO UPDATE SET state = excluded.state, state_at = excluded.state_at`, uid, ep, state, at)
		must(t, err)
	}
	week := 7 * 24 * time.Hour
	var old []int64
	for i := range 6 {
		old = append(old, addEp(fmt.Sprintf("old%d", i), time.Duration(i+2)*week))
	}
	older := addEp("older-new", 2*time.Hour) // two new episodes from one fetch
	newest := addEp("newest", time.Hour)

	fresh, err := s.CreateUser("fresh", false)
	must(t, err)
	must(t, s.Subscribe(fresh, show, false))
	skipper, err := s.CreateUser("skipper", false)
	must(t, err)
	must(t, s.Subscribe(skipper, show, false))
	for _, ep := range old {
		setState(skipper, ep, "dismissed", 0)
	}
	never, err := s.CreateUser("never", false)
	must(t, err)
	must(t, s.Subscribe(never, show, false))
	nv := PrepareNever
	must(t, s.UpdateSubscription(never, show, SubscriptionPatch{Prepare: &nv}))
	always, err := s.CreateUser("always", false)
	must(t, err)
	must(t, s.Subscribe(always, show, false))
	al := PrepareAlways
	must(t, s.UpdateSubscription(always, show, SubscriptionPatch{Prepare: &al}))
	for _, u := range []int64{fresh, skipper, never, always} {
		setState(u, older, "inbox", time.Hour)
		setState(u, newest, "inbox", time.Hour)
	}

	cases := []struct {
		name string
		user int64
		ep   int64
		want Ahead
	}{
		{"no history, newest", fresh, newest, Ahead{LevelUsually, ReasonLearning}},
		{"no history, older one of the batch", fresh, older, Ahead{LevelUsually, ReasonLearning}},
		{"learned skip, newest", skipper, newest, Ahead{LevelUsually, ReasonNewest}},
		{"learned skip, older one", skipper, older, Ahead{LevelNone, ReasonLearned}},
		{"never, newest", never, newest, Ahead{LevelNone, ReasonSetting}},
		{"always", always, older, Ahead{LevelAlways, ReasonSetting}},
	}
	for _, c := range cases {
		got, err := s.PrepareAhead(c.user, c.ep)
		must(t, err)
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}

	// Three dismissed episodes are still too few to judge: learning.
	few, err := s.CreateUser("few", false)
	must(t, err)
	must(t, s.Subscribe(few, show, false))
	for _, ep := range old[:3] {
		setState(few, ep, "dismissed", 0)
	}
	setState(few, older, "inbox", time.Hour)
	if got, _ := s.PrepareAhead(few, older); got != (Ahead{LevelUsually, ReasonLearning}) {
		t.Errorf("three decided episodes: %+v", got)
	}
	// A fourth makes it a learned skip.
	setState(few, old[3], "dismissed", 0)
	if got, _ := s.PrepareAhead(few, older); got != (Ahead{LevelNone, ReasonLearned}) {
		t.Errorf("four dismissed: %+v", got)
	}

	// On subscribe: the newest episode, unless Never; nothing for a stranger.
	if ep, ok, err := s.NewestToPrepare(fresh, show); err != nil || !ok || ep != newest {
		t.Errorf("subscribe, auto: %d %v %v", ep, ok, err)
	}
	if _, ok, _ := s.NewestToPrepare(never, show); ok {
		t.Error("subscribe, never: prepared")
	}
	stranger, err := s.CreateUser("stranger", false)
	must(t, err)
	if _, ok, _ := s.NewestToPrepare(stranger, show); ok {
		t.Error("no subscription: prepared")
	}
	empty, _, err := s.EnsureShow("https://feeds.example/empty")
	must(t, err)
	must(t, s.Subscribe(fresh, empty, false))
	if _, ok, _ := s.NewestToPrepare(fresh, empty); ok {
		t.Error("show without episodes: prepared")
	}

	// SetPrepared only raises.
	must(t, s.SetPrepared(fresh, newest, LevelAlways))
	must(t, s.SetPrepared(fresh, newest, LevelUsually))
	var lvl int
	must(t, s.db.QueryRow(`SELECT prepared FROM user_episodes WHERE user_id = ? AND episode_id = ?`, fresh, newest).Scan(&lvl))
	if lvl != LevelAlways {
		t.Errorf("SetPrepared lowered the level to %d", lvl)
	}
}

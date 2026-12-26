// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"phon/internal/auth"
)

// userRows counts what a user has in every table that holds per-user data.
func userRows(t *testing.T, s *Store, id int64) map[string]int {
	t.Helper()
	out := map[string]int{}
	for table, col := range map[string]string{
		"users": "id", "credentials": "user_id", "sessions": "user_id", "push_subscriptions": "user_id",
		"subscriptions": "user_id", "user_episodes": "user_id", "skip_rules": "user_id", "chapter_choices": "user_id",
		"debug_events": "user_id", "access_codes": "user_id", "ai_usage": "user_id",
		"listen_spans": "user_id", "listen_days": "user_id", "listen_episodes": "user_id",
	} {
		var n int
		must(t, s.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE `+col+` = ?`, id).Scan(&n))
		out[table] = n
	}
	return out
}

func fillUser(t *testing.T, s *Store, id, show, episode int64) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	a := s.Auth()
	_, err := a.AddCredential(ctx, auth.Credential{UserID: id, CredentialID: []byte{byte(id), 7}, Data: []byte(`{}`), CreatedAt: now})
	must(t, err)
	must(t, a.CreateSession(ctx, auth.Session{TokenHash: "s" + string(rune('a'+id)), UserID: id, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}))
	_, err = a.CreateAccessCode(ctx, auth.AccessCode{CodeHash: "c" + string(rune('a'+id)), UserID: id, CreatedAt: now})
	must(t, err)
	must(t, s.PutPushSubscription(id, "https://push.example/"+string(rune('a'+id)), "p", "a", "Phone"))
	must(t, s.Subscribe(id, show, false))
	must(t, s.SetState(id, episode, StateQueued, 0))
	_, err = s.SetPosition(id, episode, 120, now.UnixMilli())
	must(t, err)
	var chapter int64
	must(t, s.db.QueryRow(`INSERT INTO chapters (episode_id, source, title, start, created_at) VALUES (?, 'feed', 'Ad', 0, 0) RETURNING id`, episode).Scan(&chapter))
	_, err = s.db.Exec(`INSERT INTO chapter_choices (user_id, chapter_id, action, updated_at) VALUES (?, ?, 'skip', 0)`, id, chapter)
	must(t, err)
	_, err = s.db.Exec(`INSERT INTO skip_rules (user_id, show_id, matcher, value, action, updated_at) VALUES (?, ?, 'kind', 'ad', 'skip', 0)`, id, show)
	must(t, err)
	must(t, s.AddDebugEvents(id, []DebugEvent{{At: now.UnixMilli(), Kind: "audio.play"}}))
	must(t, s.RecordAIUsage(id, "anthropic", "chapters", false, 10, 5))
	if r, err := s.AddListens(id, []ListenSpan{{ID: "span-1", EpisodeID: episode, StartedAt: now.UnixMilli() - 60_000, EndedAt: now.UnixMilli(), ListenedS: 60, Client: "web"}}); err != nil || r.Stored != 1 {
		t.Fatalf("listens: %+v %v", r, err)
	}
}

func TestDeleteAccount(t *testing.T) {
	s := testStore(t)
	admin, _ := s.CreateUser("admin", true)
	alice, _ := s.CreateUser("alice", false)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "Show", Episodes: []EpisodeUpdate{ep(1, time.Now())}, Next: time.Now().Add(time.Hour)})
	must(t, err)
	episode := res.NewEpisodes[0]
	fillUser(t, s, alice, show, episode)
	fillUser(t, s, admin, show, episode)

	for table, n := range userRows(t, s, alice) {
		if n == 0 {
			t.Fatalf("test setup left %s empty", table)
		}
	}
	must(t, s.DeleteUser(alice))
	for table, n := range userRows(t, s, alice) {
		if n != 0 {
			t.Errorf("%s: %d rows left after deleting the account", table, n)
		}
	}
	// the shared show and episode stay for others
	if _, err := s.EpisodeFor(admin, episode); err != nil {
		t.Fatalf("shared episode gone: %v", err)
	}

	// the last admin cannot delete themselves
	if err := s.DeleteUser(admin); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("last admin deleted: %v", err)
	}
	if userRows(t, s, admin)["users"] != 1 {
		t.Fatal("refused deletion still removed the admin")
	}
}

func TestDemoReset(t *testing.T) {
	s := testStore(t)
	if id, err := s.DemoUser(); err != nil || id != 0 {
		t.Fatalf("demo user before setup: %d %v", id, err)
	}
	demo, _ := s.CreateUser("appreview", false)
	must(t, s.SetDemoUser(demo))
	if id, _ := s.DemoUser(); id != demo {
		t.Fatalf("demo user = %d", id)
	}
	fetched, _, _ := s.EnsureShow("https://example.com/a")
	now := time.Now()
	res, err := s.ApplyFetch(fetched, ShowUpdate{Title: "A", Next: now.Add(time.Hour),
		Episodes: []EpisodeUpdate{ep(1, now.Add(-2*time.Hour)), ep(2, now.Add(-time.Hour)), ep(3, now)}})
	must(t, err)
	fresh, _, _ := s.EnsureShow("https://example.com/b")
	fillUser(t, s, demo, fetched, res.NewEpisodes[0])
	before, _ := s.Sync(demo, 0)

	r, err := s.ResetDemoUser(demo, []int64{fetched, fresh})
	must(t, err)
	if r.Shows != 2 || r.Unfetched != 1 || r.Inbox != 1 || len(r.Queued) != 1 || r.Queued[0] != res.NewEpisodes[2] {
		t.Fatalf("reset: %+v", r)
	}
	rows := userRows(t, s, demo)
	for _, table := range []string{"push_subscriptions", "skip_rules", "chapter_choices", "debug_events", "ai_keys"} {
		if rows[table] != 0 {
			t.Errorf("%s not cleared", table)
		}
	}
	if rows["sessions"] != 1 || rows["access_codes"] != 1 || rows["credentials"] != 1 {
		t.Errorf("reset touched sign-in: %v", rows)
	}
	lib, _ := s.Library(demo)
	if len(lib) != 2 {
		t.Fatalf("library: %d shows", len(lib))
	}
	q, _ := s.Queue(demo)
	in, _ := s.Inbox(demo)
	if len(q) != 1 || len(in) != 1 || q[0].Position != 0 {
		t.Fatalf("queue %+v inbox %+v", q, in)
	}
	// The reviewer's app learns about yesterday's episodes through sync.
	changes, _ := s.Sync(demo, before.Seq)
	cleared := false
	for _, e := range changes.Episodes {
		if e.ID == res.NewEpisodes[0] && e.State == StateNone && e.Position == 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("reset episode not in sync: %+v", changes.Episodes)
	}

	must(t, s.DeleteUser(demo))
	if id, _ := s.DemoUser(); id != 0 {
		t.Fatal("deleted demo account still reported")
	}
	if _, err := s.ResetDemoUser(demo, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reset of a deleted user: %v", err)
	}
}

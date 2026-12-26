// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"testing"
	"time"

	"phon/internal/store"
)

func TestListensAPI(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.st.CreateUser("alice", false)
	show, _, _ := e.st.EnsureShow("https://example.com/feed")
	e.st.Subscribe(alice, show, false)
	res, _ := e.st.ApplyFetch(show, store.ShowUpdate{Title: "Show", Next: time.Now(), Episodes: []store.EpisodeUpdate{{GUID: "1", Title: "Ep", PublishedAt: time.Now(), Duration: 3600}}})
	now := time.Now().UnixMilli()
	span := map[string]any{"id": "s-1", "episode_id": res.NewEpisodes[0], "started_at": now - 120_000, "ended_at": now,
		"tz_offset_min": 0, "from_s": 0, "to_s": 180, "listened_s": 120, "speed": 1.5, "client": "web", "output": "headphones"}

	var r store.ListenResult
	if c := e.do(alice, "POST", "/api/listens", []any{span, span}, &r); c != 200 || r.Stored != 1 || r.Duplicate != 1 || !r.History {
		t.Fatalf("post: %d %+v", c, r)
	}
	if c := e.do(alice, "POST", "/api/listens", map[string]any{"id": "x"}, nil); c != 400 {
		t.Fatalf("not an array: %d", c)
	}
	if c := e.do(alice, "POST", "/api/listens", make([]any, 501), nil); c != 400 {
		t.Fatalf("501 spans: %d", c)
	}

	var st store.Stats
	today := time.Now().UTC().Format("2006-01-02")
	if c := e.do(alice, "GET", "/api/stats?range=week&date="+today, nil, &st); c != 200 || st.ListenedS != 120 || st.Saved.SpeedS != 60 || st.FirstDay != today {
		t.Fatalf("stats: %d %+v", c, st)
	}
	if c := e.do(alice, "GET", "/api/stats?range=decade", nil, nil); c != 400 {
		t.Fatalf("bad range: %d", c)
	}

	var doc struct {
		Format        string `json:"format"`
		Account       struct{ Name string }
		Subscriptions []struct {
			FeedURL string `json:"feed_url"`
		}
		Episodes  []any              `json:"episodes"`
		Bookmarks []any              `json:"bookmarks"`
		Spans     []store.ListenSpan `json:"listen_spans"`
		Days      []store.ListenDay  `json:"listen_days"`
	}
	if c := e.do(alice, "GET", "/api/export", nil, &doc); c != 200 || doc.Format != "phon-export" || doc.Account.Name != "alice" ||
		len(doc.Subscriptions) != 1 || doc.Subscriptions[0].FeedURL != "https://example.com/feed" || len(doc.Spans) != 1 || len(doc.Days) != 1 ||
		doc.Episodes == nil || doc.Bookmarks == nil {
		t.Fatalf("export: %d %+v", c, doc)
	}

	// History off: nothing stored.
	if c := e.do(alice, "PATCH", "/api/me", map[string]any{"settings_patch": map[string]any{"listening_history": false}}, nil); c != 200 {
		t.Fatalf("patch: %d", c)
	}
	span["id"] = "s-2"
	if c := e.do(alice, "POST", "/api/listens", []any{span}, &r); c != 200 || r.Stored != 0 || r.Skipped != 1 || r.History {
		t.Fatalf("history off: %d %+v", c, r)
	}
	if c := e.do(alice, "DELETE", "/api/listens", nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
	e.do(alice, "GET", "/api/stats?range=all", nil, &st)
	if st.ListenedS != 0 || st.History {
		t.Fatalf("after delete: %+v", st)
	}
}

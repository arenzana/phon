// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestAdminAndAI(t *testing.T) {
	s := testStore(t)
	admin, _ := s.CreateUser("admin", true)
	user, _ := s.CreateUser("user", false)

	if err := s.SetAdmin(admin, false); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demoted the last admin: %v", err)
	}
	if err := s.DeleteUser(admin); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("deleted the last admin: %v", err)
	}
	must(t, s.SetAdmin(user, true))
	must(t, s.SetAdmin(admin, false))
	must(t, s.SetAdmin(admin, true))
	must(t, s.SetAdmin(user, false))

	// the fixed stack: transcription needs no key, Anthropic jobs need the key
	// Parakeet alone by default; Voz when PHON_VOZ_URL is set.
	if c, err := s.ResolveAI(user, "transcribe"); err != nil || c.Model != "parakeet" || c.BaseURL != ParakeetURL {
		t.Fatalf("transcribe: %+v %v", c, err)
	}
	defer func(v string) { VozURL = v }(VozURL)
	VozURL = "http://voz:8080/v1"
	if c, err := s.ResolveAI(user, "transcribe"); err != nil || c.Model != "voz" || c.BaseURL != VozURL {
		t.Fatalf("transcribe with voz: %+v %v", c, err)
	}
	if _, err := s.ResolveAI(user, "chapters"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("chapters without a key: %v", err)
	}
	must(t, s.SetAIKey("anthropic", "server-an-key-0123"))
	c, err := s.ResolveAI(user, "chapters")
	if err != nil || c.Provider != "anthropic" || c.Model != "claude-sonnet-5-5" || c.Key != "server-an-key-0123" || c.UserKey {
		t.Fatalf("chapters: %+v %v", c, err)
	}
	var clear int
	s.db.QueryRow(`SELECT count(*) FROM ai_keys WHERE cast(key_enc AS TEXT) LIKE '%an-key%'`).Scan(&clear)
	if clear != 0 {
		t.Fatal("AI key stored in clear")
	}
	if err := s.SetAIKey("fireworks", "k"); err == nil {
		t.Fatal("unknown provider accepted")
	}
	if st, err := s.Storage(); err != nil || st.DatabaseBytes == 0 {
		t.Fatalf("storage: %+v %v", st, err)
	}
	if _, _, err := s.JobOverview(10); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FeedHealthList(); err != nil {
		t.Fatal(err)
	}
	if us, err := s.ListUsers(); err != nil || len(us) != 2 {
		t.Fatalf("users: %+v %v", us, err)
	}
}

func TestUserIDsNotReused(t *testing.T) {
	st := testStore(t)
	a, _ := st.CreateUser("admin", true)
	b, _ := st.CreateUser("b", false)
	if err := st.DeleteUser(b); err != nil {
		t.Fatal(err)
	}
	c, err := st.CreateUser("c", false)
	if err != nil {
		t.Fatal(err)
	}
	if c == b || c <= a {
		t.Fatalf("ids: a %d, deleted b %d, new c %d", a, b, c)
	}
}

// Cancelled jobs and failures a later run made good are not failures: the
// admin page neither counts nor lists them, and the monthly AI count skips them.
func TestJobOverviewDropsCancelledAndSuperseded(t *testing.T) {
	s := testStore(t)
	now := time.Now()
	show, _, _ := s.EnsureShow("https://example.com/feed")
	res, _ := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{ep(1, now), ep(2, now), ep(3, now), ep(4, now)}, Next: now})
	e := res.NewEpisodes
	ms := now.UnixMilli()
	add := func(kind string, ep int64, status, lastErr string) {
		t.Helper()
		_, err := s.db.Exec(`INSERT INTO jobs (kind, payload, status, last_error, created_at, finished_at) VALUES (?, json_object('episode', ?), ?, ?, ?, ?)`,
			kind, ep, status, lastErr, ms, ms)
		must(t, err)
	}
	add("ai.transcribe", e[0], "failed", "cancelled: no AI backfill of older episodes") // cancelled
	add("ai.transcribe", e[1], "failed", "voz: timeout")                                // transcript made later
	must(t, s.PutTranscript(e[1], TranscriptSTT, "parakeet", "en", []byte(`[{"start":0,"end":1,"text":"Hi."}]`)))
	add("ai.chapters", e[2], "failed", "overloaded") // a newer run finished
	add("ai.chapters", e[2], "done", "")
	add("ai.chapters", e[3], "failed", "overloaded") // a real one

	counts, list, err := s.JobOverview(50)
	must(t, err)
	failed := 0
	for _, c := range counts {
		if c.Status == "failed" {
			failed += c.Count
		}
	}
	var listed []int64
	for _, j := range list {
		if j.Status == "failed" {
			var p struct{ Episode int64 }
			json.Unmarshal([]byte(j.Payload), &p)
			listed = append(listed, p.Episode)
		}
	}
	if failed != 1 || len(listed) != 1 || listed[0] != e[3] {
		t.Fatalf("failed count %d, listed %v; want 1, [%d]", failed, listed, e[3])
	}
	ai, err := s.AIFailuresThisMonth()
	must(t, err)
	if len(ai) != 1 || ai["ai.chapters"] != 1 {
		t.Fatalf("AI failures this month: %v", ai)
	}
}

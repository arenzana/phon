// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"fmt"
	"sort"
	"testing"
	"time"
)

// Each episode below has stored audio, untouched for weeks, and one reason
// to keep it (or none). Only the ones nobody needs come back.
func TestUnusedAudioKeepConditions(t *testing.T) {
	s := testStore(t)
	u, err := s.CreateUser("ana", false)
	must(t, err)
	show, _, err := s.EnsureShow("https://example.com/feed.xml")
	must(t, err)
	var ups []EpisodeUpdate
	for i := 1; i <= 13; i++ {
		ups = append(ups, ep(i, time.Now().Add(-time.Duration(i)*time.Hour)))
	}
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "Show", Next: time.Now(), Episodes: ups})
	must(t, err)
	ids := map[string]int64{}
	names := []string{"played", "inbox", "queued", "inProgress", "dismissed", "recentlyLetGo", "openJob", "openEdgeJob", "pendingRendition", "noUsers", "recentlyUsedFile", "snoozed", "renditionOnly"}
	for i, n := range names {
		ids[n] = res.NewEpisodes[i]
	}
	old := time.Now().Add(-30 * 24 * time.Hour).UnixMilli()
	recent := time.Now().Add(-2 * 24 * time.Hour).UnixMilli()
	for n, id := range ids {
		if n != "renditionOnly" {
			must(t, s.PutAsset(Asset{EpisodeID: id, Path: fmt.Sprintf("/data/assets/%d.mp3", id), Bytes: 1000, SHA256: "x"}))
		}
	}
	exec := func(q string, a ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, a...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE assets SET last_used_at = ?, fetched_at = ?`, old, old)
	state := func(n, st string, pos float64, at int64) {
		exec(`INSERT OR REPLACE INTO user_episodes (user_id, episode_id, state, position, state_at, position_at, played_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			u, ids[n], st, pos, at, at, at)
	}
	state("played", "played", 0, old)
	state("inbox", "inbox", 0, old)
	state("queued", "queued", 0, old)
	state("inProgress", "none", 1234, old)
	state("dismissed", "dismissed", 600, old)
	state("recentlyLetGo", "played", 0, recent)
	state("openJob", "played", 0, old)
	state("openEdgeJob", "played", 0, old)
	state("pendingRendition", "played", 0, old)
	state("recentlyUsedFile", "played", 0, old)
	state("snoozed", "snoozed", 0, old)
	state("renditionOnly", "played", 0, old)
	exec(`INSERT INTO jobs (kind, payload, status, created_at) VALUES ('ai.transcribe', ?, 'queued', ?)`, fmt.Sprintf(`{"episode":%d}`, ids["openJob"]), old)
	exec(`INSERT INTO jobs (kind, payload, status, created_at) VALUES ('audio', ?, 'done', ?)`, fmt.Sprintf(`{"episode":%d}`, ids["played"]), old) // finished: no hold
	exec(`INSERT INTO edge_jobs (episode_id, status, audio_etag, created_at, deadline_at) VALUES (?, 'open', 'e', ?, ?)`, ids["openEdgeJob"], old, old)
	exec(`INSERT INTO renditions (episode_id, stage, key, settings, status, created_at, last_used_at) VALUES (?, 'final', 'k', '{}', 'running', ?, ?)`, ids["pendingRendition"], old, old)
	exec(`INSERT INTO renditions (episode_id, stage, key, settings, status, path, bytes, created_at, last_used_at) VALUES (?, 'final', 'k', '{}', 'ready', '/data/renditions/r.m4a', 500, ?, ?)`, ids["renditionOnly"], old, old)
	exec(`UPDATE assets SET last_used_at = ? WHERE episode_id = ?`, recent, ids["recentlyUsedFile"])

	got, err := s.UnusedAudio(time.Now().Add(-7*24*time.Hour), 100)
	must(t, err)
	var gotNames []string
	var bytes int64
	for _, a := range got {
		for n, id := range ids {
			if id == a.EpisodeID {
				gotNames = append(gotNames, n)
			}
		}
		bytes += a.Bytes
	}
	sort.Strings(gotNames)
	want := []string{"dismissed", "noUsers", "played", "renditionOnly"}
	if fmt.Sprint(gotNames) != fmt.Sprint(want) {
		t.Fatalf("unused audio = %v, want %v", gotNames, want)
	}
	if bytes != 3500 {
		t.Fatalf("bytes = %d", bytes)
	}

	// Removing them keeps the transcript and the episode itself.
	must(t, s.PutTranscript(ids["played"], "stt", "parakeet", "en", []byte(`[{"start":0,"end":1,"text":"hi"}]`)))
	for _, a := range got {
		must(t, s.ForgetAudio(a.EpisodeID))
	}
	must(t, s.AudioFreed(len(got), bytes))
	must(t, s.AudioFreed(1, 10))
	if _, err := s.Transcript(ids["played"], ""); err != nil {
		t.Fatalf("transcript lost: %v", err)
	}
	if _, err := s.Asset(ids["played"]); err != ErrNotFound {
		t.Fatalf("asset still there: %v", err)
	}
	st, err := s.Storage()
	must(t, err)
	if st.FreedEpisodes != 5 || st.FreedBytes != 3510 {
		t.Fatalf("freed totals: %d %d", st.FreedEpisodes, st.FreedBytes)
	}
	again, _ := s.UnusedAudio(time.Now().Add(-7*24*time.Hour), 100)
	if len(again) != 0 {
		t.Fatalf("second pass found %d", len(again))
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"phon/internal/render"
	"phon/internal/store"
)

// A show nobody has followed for over a week: dry run counts and keeps the
// file; on removes it and its row; the show and episode stay.
func TestPruneUnfollowed(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "u.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	past := time.Now().Add(-9 * 24 * time.Hour)
	st.Now = func() time.Time { return past }
	u, _ := st.CreateUser("u", false)
	show, _, _ := st.EnsureShow("https://example.com/feed")
	st.Subscribe(u, show, true)
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "S", Next: past, Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: past, EnclosureURL: "https://example.com/a.mp3"}}})
	ep := res.NewEpisodes[0]
	m := &Manager{Store: st, Dir: filepath.Join(dir, "media"), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := m.Init(); err != nil {
		t.Fatal(err)
	}
	file := m.path("assets", "1.src")
	if err := os.WriteFile(file, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.PutAsset(store.Asset{EpisodeID: ep, Path: file, Bytes: 1000, SHA256: "x", ContentType: "audio/mpeg", Duration: 60}); err != nil {
		t.Fatal(err)
	}
	st.Unsubscribe(u, show)
	st.MarkUnfollowed()
	st.Now = time.Now

	if n, b := m.PruneUnfollowed(UnfollowedOff); n != 0 || b != 0 {
		t.Errorf("off: %d %d", n, b)
	}
	if n, b := m.PruneUnfollowed(UnfollowedDryRun); n != 1 || b != 1000 {
		t.Errorf("dry run: %d episodes, %d bytes", n, b)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("dry run removed the file: %v", err)
	}
	if _, err := st.Asset(ep); err != nil {
		t.Fatalf("dry run removed the row: %v", err)
	}
	if n, b := m.PruneUnfollowed(UnfollowedOn); n != 1 || b != 1000 {
		t.Errorf("on: %d episodes, %d bytes", n, b)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("file still there: %v", err)
	}
	if _, err := st.Asset(ep); err == nil {
		t.Error("asset row still there")
	}
	if e, err := st.EpisodeFor(u, ep); err != nil || e.Title != "One" {
		t.Errorf("episode gone: %+v %v", e, err)
	}
}

// The legacy-renditions clean-up: off does nothing, dry-run only counts
// (files and rows stay), on removes the listed files and rows and keeps
// the standard rendition and the kept ones.
func TestPruneLegacyRenditions(t *testing.T) {
	st, m, ep, _ := scheduleFixture(t, "a")
	file := func(name string) string {
		p := filepath.Join(m.Dir, "renditions", name)
		if err := os.WriteFile(p, []byte("12345"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	std := file("std.m4a")
	old := file("old.m4a")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.PutRendition(store.Rendition{EpisodeID: ep, Key: render.StandardKey(), Path: std, Bytes: 5, ContentType: "audio/mp4", Settings: []byte(`{}`)}))
	must(st.PutRendition(store.Rendition{EpisodeID: ep, Key: "oldkey", Path: old, Bytes: 5, ContentType: "audio/mp4", Settings: []byte(`{}`)}))
	// Just used: kept for a day.
	if n, b := m.PruneLegacyRenditions(LegacyDryRun); n != 0 || b != 0 {
		t.Fatalf("recently used: %d %d", n, b)
	}
	st.Now = func() time.Time { return time.Now().Add(-48 * time.Hour) }
	st.Rendition(ep, "oldkey") // last used two days ago
	st.Now = time.Now

	if n, _ := m.PruneLegacyRenditions(LegacyOff); n != 0 {
		t.Fatal("off counted")
	}
	if n, b := m.PruneLegacyRenditions(LegacyDryRun); n != 1 || b != 5 {
		t.Fatalf("dry run: %d %d", n, b)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("dry run deleted the file")
	}
	if _, err := st.Rendition(ep, "oldkey"); err != nil {
		t.Fatal("dry run deleted the row")
	}
	// (Reading it marked it used again: age it once more.)
	st.Now = func() time.Time { return time.Now().Add(-48 * time.Hour) }
	st.Rendition(ep, "oldkey")
	st.Now = time.Now
	if n, b := m.PruneLegacyRenditions(LegacyOn); n != 1 || b != 5 {
		t.Fatalf("on: %d %d", n, b)
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("file left")
	}
	if _, err := st.Rendition(ep, "oldkey"); err == nil {
		t.Fatal("row left")
	}
	if _, err := os.Stat(std); err != nil {
		t.Fatal("the standard rendition's file went")
	}
	if _, err := st.Rendition(ep, render.StandardKey()); err != nil {
		t.Fatal("the standard rendition's row went")
	}
}

// A rendition from before the sound redesign asked for by key (?v=) is
// still served to a player that is on it; an unknown key falls back to the
// normal answer.
func TestServeLegacyKey(t *testing.T) {
	st, m, ep, us := scheduleFixture(t, "a")
	p := filepath.Join(m.Dir, "renditions", "old.m4a")
	os.WriteFile(p, []byte("legacy-bytes"), 0o600)
	if err := st.PutRendition(store.Rendition{EpisodeID: ep, Key: "oldkey", Path: p, Bytes: 12, ContentType: "audio/mp4", Settings: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	m.Serve(rec, httptest.NewRequest("GET", "/audio?v=oldkey", nil), us[0], ep)
	if rec.Code != 200 || rec.Body.String() != "legacy-bytes" || rec.Header().Get("ETag") == "" {
		t.Fatalf("legacy key: %d %q", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/audio?v=nokey&download=1", nil)
	m.Serve(rec, req, us[0], ep)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("unknown key: %d", rec.Code)
	}
}

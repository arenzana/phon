// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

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

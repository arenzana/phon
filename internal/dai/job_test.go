// SPDX-License-Identifier: AGPL-3.0-or-later

package dai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/store"
)

func TestDetectionJob(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	part := func(seed, d, f int) string {
		n, s := "n"+itoa(seed), "s"+itoa(seed)
		return "anoisesrc=d=" + itoa(d) + ":c=pink:seed=" + itoa(seed) + ":a=0.3[" + n + "];sine=f=" + itoa(f) + ":d=" + itoa(d) + "[" + s + "];[" + n + "][" + s + "]amix=inputs=2"
	}
	cat := func(name string, parts ...string) string {
		graph, labels := "", ""
		for i, p := range parts {
			graph += p + "[p" + itoa(i) + "];"
			labels += "[p" + itoa(i) + "]"
		}
		return gen(t, filepath.Join(dir, name), graph+labels+"concat=n="+itoa(len(parts))+":v=0:a=1")
	}
	c1, c2, c3, c4 := part(1, 60, 220), part(2, 90, 330), part(3, 40, 440), part(4, 30, 770)
	adX, adY := part(7, 20, 550), part(9, 25, 660)
	first := cat("first.mp3", c1, adX, c2)   // Phon's copy of episode 1
	second := cat("second.mp3", adY, c1, c2) // what a second fetch of episode 1 gets
	third := cat("third.mp3", c3, adX, c4)   // episode 2: the same ad again; every fetch identical

	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		w.Header().Set("Content-Type", "audio/mpeg")
		http.ServeFile(w, r, map[string]string{"/1.mp3": second, "/2.mp3": third}[r.URL.Path])
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(dir, "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	user, _ := st.CreateUser("u", false)
	show, _, _ := st.EnsureShow(srv.URL + "/feed")
	st.Subscribe(user, show, false)
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "S", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: srv.URL + "/1.mp3", EnclosureType: "audio/mpeg"},
		{GUID: "2", Title: "Two", PublishedAt: time.Now(), EnclosureURL: srv.URL + "/2.mp3", EnclosureType: "audio/mpeg"},
	}})
	ep1, ep2 := res.NewEpisodes[0], res.NewEpisodes[1]
	put := func(ep int64, path string, dur float64) {
		b, _ := os.ReadFile(path)
		sum := sha256.Sum256(b)
		if err := st.PutAsset(store.Asset{EpisodeID: ep, Path: path, Bytes: int64(len(b)), SHA256: hex.EncodeToString(sum[:]), ContentType: "audio/mpeg", Duration: dur}); err != nil {
			t.Fatal(err)
		}
	}
	put(ep1, first, 170)
	put(ep2, third, 90)

	var told atomic.Int32
	m := &Manager{Store: st, Client: http.DefaultClient, TmpDir: dir, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Changed: func(...int64) { told.Add(1) }}
	run := func(ep int64) {
		t.Helper()
		b, _ := json.Marshal(job{Episode: ep})
		if err := m.run(context.Background(), b); err != nil {
			t.Fatal(err)
		}
	}

	// Episode 1: the second fetch lacks the mid-roll, so it is an inserted ad, skipped by default.
	run(ep1)
	chs, _ := st.Chapters(user, ep1)
	if len(chs) != 1 || chs[0].Kind != "ad" || chs[0].Source != "detected" || !chs[0].Skip || !near(chs[0].Start, 60, 0.7) || !near(chs[0].End, 80, 0.7) || chs[0].FingerprintID == 0 {
		t.Fatalf("episode 1 chapters: %+v", chs)
	}
	if r, _ := st.DAIResultFor(ep1); r.Method != "diff" || len(r.Spans) != 1 {
		t.Fatalf("episode 1 result: %+v", r)
	}
	if told.Load() == 0 {
		t.Fatal("listeners not told")
	}
	// A publisher transcript made without the ad moves around it: 70 s of
	// content is 90 s into Phon's copy.
	st.PutTranscript(ep1, "feed", "vtt", "en", []byte(`[{"start":10,"end":20,"text":"before"},{"start":70,"end":75,"text":"after"},{"start":140,"end":150,"text":"end"}]`))
	tr, _ := st.Transcript(ep1, "")
	var segs []struct{ Start float64 }
	json.Unmarshal(tr.Segments, &segs)
	if len(segs) != 3 || segs[0].Start != 10 || !near(segs[1].Start, 90, 0.7) || !near(segs[2].Start, 160, 0.7) {
		t.Fatalf("transcript not shifted: %s", tr.Segments)
	}
	// Running again changes nothing (choices on the chapter survive).
	n := told.Load()
	st.PutDAIResult(store.DAIResult{EpisodeID: ep1, ShowID: show, AssetSHA: "old", Method: "diff"})
	run(ep1)
	if told.Load() != n {
		t.Fatal("an unchanged result was written again")
	}

	// Episode 2: every fetch is identical, yet the library knows the ad.
	run(ep2)
	chs, _ = st.Chapters(user, ep2)
	if len(chs) != 1 || !near(chs[0].Start, 40, 0.8) || !near(chs[0].End, 60, 0.8) || chs[0].Confidence < 0.95 {
		t.Fatalf("episode 2 chapters: %+v", chs)
	}
	if r, _ := st.DAIResultFor(ep2); r.Method != "identical" {
		t.Fatalf("episode 2 result: %+v", r)
	}
	if fetches.Load() != 3 {
		t.Fatalf("%d second fetches", fetches.Load())
	}
}

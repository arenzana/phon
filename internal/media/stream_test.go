// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"phon/internal/render"
	"phon/internal/store"
)

// growingFixture is a store, a manager and a slow publisher: /sized.mp3
// sends its Content-Length, /chunked.mp3 does not.
type growingFixture struct {
	m              *Manager
	st             *store.Store
	user           int64
	sized, chunked int64
	audio          []byte
}

func newGrowingFixture(t *testing.T) *growingFixture {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp3")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=300:duration=30", "-b:a", "64k", src).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	audio, _ := os.ReadFile(src)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		if r.URL.Path == "/sized.mp3" {
			w.Header().Set("Content-Length", strconv.Itoa(len(audio)))
		}
		for i := 0; i < len(audio); i += 16 << 10 {
			w.Write(audio[i:min(i+16<<10, len(audio))])
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
	}))
	t.Cleanup(srv.Close)
	st, err := store.Open(filepath.Join(dir, "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	user, _ := st.CreateUser("u", false)
	show, _, _ := st.EnsureShow(srv.URL + "/feed")
	st.Subscribe(user, show, true)
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "S", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "Sized", PublishedAt: time.Now(), EnclosureURL: srv.URL + "/sized.mp3", EnclosureType: "audio/mpeg"},
		{GUID: "2", Title: "Chunked", PublishedAt: time.Now(), EnclosureURL: srv.URL + "/chunked.mp3", EnclosureType: "audio/mpeg"},
	}})
	m := &Manager{Store: st, Renderer: &render.Renderer{}, Client: http.DefaultClient, Dir: filepath.Join(dir, "media"), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := m.Init(); err != nil {
		t.Fatal(err)
	}
	return &growingFixture{m: m, st: st, user: user, sized: res.NewEpisodes[0], chunked: res.NewEpisodes[1], audio: audio}
}

func (g *growingFixture) download(id int64, hdr map[string]string) *http.Response {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/episodes/x/audio?download=1", nil)
	req.Header.Set("X-Phon-Client", "native")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	g.m.Serve(rec, req, g.user, id)
	return rec.Result()
}

// A native download no longer waits for the server's copy and its analysis:
// it is served from the growing copy, with the finished file's ETag.
func TestDownloadFromGrowingCopy(t *testing.T) {
	g := newGrowingFixture(t)
	res := g.download(g.sized, nil)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !bytes.Equal(body, g.audio) {
		t.Fatalf("download: %d, %d bytes, want 200 and %d bytes", res.StatusCode, len(body), len(g.audio))
	}
	if res.Header.Get("Content-Length") != strconv.Itoa(len(g.audio)) || res.Header.Get("X-Phon-Audio") != "original" {
		t.Fatalf("headers: %v", res.Header)
	}
	etag := res.Header.Get("ETag")
	f, _ := g.m.fillFor(g.sized)
	if _, err := f.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	a, err := g.st.Asset(g.sized)
	if err != nil || etag == "" || assetETag(a) != etag {
		t.Fatalf("ETag %q while growing, %q stored (%v)", etag, assetETag(a), err)
	}
	// The finished file answers with the same ETag.
	again := g.download(g.sized, nil)
	if again.StatusCode != 200 || again.Header.Get("ETag") != etag {
		t.Fatalf("finished copy: %d %q, want 200 %q", again.StatusCode, again.Header.Get("ETag"), etag)
	}
}

// A resume (Range + If-Range) while the copy grows gets 206 with the full
// length; an If-Range naming another copy gets all of this one.
func TestResumeWhileGrowing(t *testing.T) {
	g := newGrowingFixture(t)
	f, err := g.m.fillFor(g.sized)
	if err != nil {
		t.Fatal(err)
	}
	if written, _, done, _, _ := f.state(); done || written >= int64(len(g.audio)) {
		t.Fatal("the copy should still be arriving")
	}
	n := len(g.audio)
	res := g.download(g.sized, map[string]string{"Range": "bytes=1000-", "If-Range": f.etag()})
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 206 || !bytes.Equal(body, g.audio[1000:]) {
		t.Fatalf("resume: %d, %d bytes", res.StatusCode, len(body))
	}
	if cr := res.Header.Get("Content-Range"); cr != "bytes 1000-"+strconv.Itoa(n-1)+"/"+strconv.Itoa(n) || res.Header.Get("ETag") != f.etag() {
		t.Fatalf("resume headers: %v", res.Header)
	}
	other := g.download(g.sized, map[string]string{"Range": "bytes=1000-", "If-Range": `"o-1-someothercopy"`})
	body, _ = io.ReadAll(other.Body)
	if other.StatusCode != 200 || len(body) != n {
		t.Fatalf("If-Range mismatch: %d, %d bytes, want 200 and %d", other.StatusCode, len(body), n)
	}
	// And the same on the finished file.
	if _, err := f.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	done := g.download(g.sized, map[string]string{"Range": "bytes=1000-", "If-Range": f.etag()})
	if done.StatusCode != 206 || done.Header.Get("Content-Range") != "bytes 1000-"+strconv.Itoa(n-1)+"/"+strconv.Itoa(n) {
		t.Fatalf("resume of the finished copy: %d %v", done.StatusCode, done.Header)
	}
}

// Without a length from the publisher, a download waits for the copy (202,
// Retry-After) and the status shows the fetch's progress.
func TestDownloadWaitsWithoutLength(t *testing.T) {
	g := newGrowingFixture(t)
	res := g.download(g.chunked, nil)
	if res.StatusCode != 202 || res.Header.Get("Retry-After") != "3" {
		t.Fatalf("chunked: %d Retry-After %q, want 202 and 3", res.StatusCode, res.Header.Get("Retry-After"))
	}
	st, err := g.m.InfoFor(g.user, g.chunked, true)
	if err != nil || st.State != "preparing" || st.Fetch == nil || st.Fetch.Total != -1 {
		t.Fatalf("status while fetching: %+v %v", st, err)
	}
	f, _ := g.m.fillFor(g.chunked)
	if _, err := f.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, _ = g.m.InfoFor(g.user, g.chunked, true)
	if st.State != "original" || st.Fetch != nil {
		t.Fatalf("status after the fetch: %+v", st)
	}
	if res := g.download(g.chunked, nil); res.StatusCode != 200 {
		t.Fatalf("download after the fetch: %d", res.StatusCode)
	}
}

// The analysis runs on the copy as it arrives and matches the file's.
func TestAnalysisWhileFetching(t *testing.T) {
	g := newGrowingFixture(t)
	asset, oa, err := g.m.downloadAnalysing(context.Background(), g.sized)
	if err != nil || oa == nil {
		t.Fatalf("downloadAnalysing: %v, analysis %v", err, oa)
	}
	file, err := g.m.Renderer.AnalyzeOriginal(context.Background(), asset.Path)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(oa.Duration-file.Duration) > 0.05 || math.Abs(oa.Loudness.I-file.Loudness.I) > 0.1 || len(oa.Peaks) != len(file.Peaks) {
		t.Fatalf("stream analysis %v s %v LUFS %d peaks, file %v s %v LUFS %d peaks",
			oa.Duration, oa.Loudness.I, len(oa.Peaks), file.Duration, file.Loudness.I, len(file.Peaks))
	}
}

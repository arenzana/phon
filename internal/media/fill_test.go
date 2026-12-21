// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/render"
	"phon/internal/store"
)

// The tee: one fetch per episode, listeners served from the growing copy.
func TestFillTee(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp3")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=300:duration=30", "-b:a", "64k", src).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	audio, _ := os.ReadFile(src)
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		w.Header().Set("Content-Type", "audio/mpeg")
		if r.URL.Path == "/sized.mp3" {
			w.Header().Set("Content-Length", strconv.Itoa(len(audio)))
		}
		// Slowly, so listeners arrive while it is still coming in.
		for i := 0; i < len(audio); i += 16 << 10 {
			w.Write(audio[i:min(i+16<<10, len(audio))])
			w.(http.Flusher).Flush()
			time.Sleep(15 * time.Millisecond)
		}
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(dir, "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	user, _ := st.CreateUser("u", false)
	show, _, _ := st.EnsureShow(srv.URL + "/feed")
	st.Subscribe(user, show, true)
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "S", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "Sized", PublishedAt: time.Now(), EnclosureURL: srv.URL + "/sized.mp3", EnclosureType: "audio/mpeg"},
		{GUID: "2", Title: "Chunked", PublishedAt: time.Now(), EnclosureURL: srv.URL + "/chunked.mp3", EnclosureType: "audio/mpeg"},
		{GUID: "3", Title: "Probed", PublishedAt: time.Now(), EnclosureURL: srv.URL + "/probed.mp3", EnclosureType: "audio/mpeg"},
	}})
	sized, chunked, probed := res.NewEpisodes[0], res.NewEpisodes[1], res.NewEpisodes[2]
	m := &Manager{Store: st, Renderer: &render.Renderer{}, Client: http.DefaultClient, Dir: filepath.Join(dir, "media"), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := m.Init(); err != nil {
		t.Fatal(err)
	}
	get := func(ctx context.Context, id int64, rng string) *http.Response {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/audio", nil).WithContext(ctx)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		m.stream(rec, req, id)
		return rec.Result()
	}

	// A listener who leaves at once does not stop the fetch.
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	get(gone, sized, "bytes=0-")

	// A seek near the end waits for those bytes, and they are the right ones.
	n := len(audio)
	far := get(context.Background(), sized, "bytes="+strconv.Itoa(n-1000)+"-")
	b, _ := io.ReadAll(far.Body)
	if far.StatusCode != 206 || far.Header.Get("Content-Range") != "bytes "+strconv.Itoa(n-1000)+"-"+strconv.Itoa(n-1)+"/"+strconv.Itoa(n) || !bytes.Equal(b, audio[n-1000:]) {
		t.Fatalf("far range: %d %q, %d bytes", far.StatusCode, far.Header.Get("Content-Range"), len(b))
	}
	// The whole file, and the job's download: still the same single fetch.
	whole := get(context.Background(), sized, "")
	b, _ = io.ReadAll(whole.Body)
	if whole.StatusCode != 200 || !bytes.Equal(b, audio) {
		t.Fatalf("whole: %d, %d bytes", whole.StatusCode, len(b))
	}
	a, err := m.download(context.Background(), sized)
	if err != nil || a.Bytes != int64(n) || a.Duration < 29 {
		t.Fatalf("asset: %+v %v", a, err)
	}
	if fetches.Load() != 1 {
		t.Fatalf("%d fetches of one episode", fetches.Load())
	}

	// No Content-Length and Safari's first probe: the whole file, not a
	// 200 that ends after two bytes.
	p := get(context.Background(), probed, "bytes=0-1")
	b, _ = io.ReadAll(p.Body)
	if p.StatusCode != 200 || !bytes.Equal(b, audio) {
		t.Fatalf("probe: %d, %d bytes", p.StatusCode, len(b))
	}

	// No Content-Length: streamed from the start as it comes.
	r := get(context.Background(), chunked, "")
	b, _ = io.ReadAll(r.Body)
	if r.StatusCode != 200 || !bytes.Equal(b, audio) {
		t.Fatalf("chunked: %d, %d bytes", r.StatusCode, len(b))
	}
	if _, err := m.download(context.Background(), chunked); err != nil || fetches.Load() != 3 {
		t.Fatalf("chunked asset: %v, %d fetches", err, fetches.Load())
	}
}

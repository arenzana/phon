// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phon/internal/render"
	"phon/internal/store"
)

// A video-only episode: Phon keeps the sound as .m4a,
// with the right length, and drops the video.
func TestVideoKeepsSound(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	for _, tc := range []struct{ name, codec string }{{"aac", "aac"}, {"mp3", "libmp3lame"}} {
		src := filepath.Join(dir, tc.name+".mp4")
		if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=10:duration=8",
			"-f", "lavfi", "-i", "sine=frequency=300:duration=8", "-c:v", "libx264", "-c:a", tc.codec, "-shortest", src).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v %s", err, out)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeFile(w, r, filepath.Join(dir, strings.TrimPrefix(r.URL.Path, "/")))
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
		{GUID: "1", Title: "AAC", PublishedAt: time.Now(), EnclosureURL: srv.URL + "/aac.mp4", EnclosureType: "video/mp4"},
		{GUID: "2", Title: "MP3", PublishedAt: time.Now(), EnclosureURL: srv.URL + "/mp3.mp4", EnclosureType: "video/mp4"},
	}})
	m := &Manager{Store: st, Renderer: &render.Renderer{}, Client: http.DefaultClient, Dir: filepath.Join(dir, "media"), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := m.Init(); err != nil {
		t.Fatal(err)
	}
	for _, ep := range res.NewEpisodes {
		a, err := m.download(context.Background(), ep)
		if err != nil {
			t.Fatal(err)
		}
		if a.ContentType != "audio/mp4" || a.Duration < 7.5 || a.Duration > 8.5 {
			t.Fatalf("asset %+v", a)
		}
		out, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type,codec_name", "-of", "csv=p=0", a.Path).Output()
		if strings.Contains(string(out), "video") || !strings.Contains(string(out), "aac,audio") {
			t.Fatalf("streams: %s", out)
		}
		if fi, _ := os.Stat(a.Path); fi.Size() != a.Bytes {
			t.Fatal("size")
		}
		if _, err := os.Stat(a.Path + ".part"); !os.IsNotExist(err) {
			t.Fatal("the video was kept")
		}
	}
}

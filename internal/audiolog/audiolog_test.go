// SPDX-License-Identifier: AGPL-3.0-or-later

package audiolog

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriterCountsAndKeepsStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	w := Wrap(rec)
	if w.Status() != 0 {
		t.Fatalf("status before anything: %d", w.Status())
	}
	w.WriteHeader(http.StatusPartialContent)
	w.WriteHeader(http.StatusOK) // ignored, as net/http does
	w.Write([]byte("hello"))
	w.ReadFrom(strings.NewReader(" world"))
	w.Flush()
	if w.Status() != 206 || w.Bytes() != 11 || rec.Body.String() != "hello world" || !rec.Flushed {
		t.Fatalf("status %d bytes %d body %q flushed %v", w.Status(), w.Bytes(), rec.Body.String(), rec.Flushed)
	}
	// A body without a status is a 200.
	w2 := Wrap(httptest.NewRecorder())
	w2.Write([]byte("x"))
	if w2.Status() != 200 {
		t.Fatalf("implicit status: %d", w2.Status())
	}
	if http.ResponseWriter(w).(http.Flusher) == nil {
		t.Fatal("not a Flusher")
	}
}

// http.ServeFile through the wrapper: ranges work and the bytes are counted
// over a real connection (sendfile via ReadFrom).
func TestWriterWithServeFile(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789"), 10000)
	p := filepath.Join(t.TempDir(), "a.mp3")
	os.WriteFile(p, data, 0o644)
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lw := Wrap(w)
		lw.Header().Set("X-Phon-Audio", "original")
		lw.Header().Set("ETag", `"o-7-abc"`)
		http.ServeFile(lw, r, p)
		Log(log, lw, r, Entry{Episode: 7, User: 3, Start: time.Now()})
	}))
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/x?token=secret", nil)
	req.Header.Set("Range", "bytes=1000-")
	req.Header.Set("If-Range", `"o-7-abc"`)
	req.Header.Set("Cookie", "session=topsecret")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 206 || len(body) != len(data)-1000 {
		t.Fatalf("%d, %d bytes", res.StatusCode, len(body))
	}
	srv.Close() // the handler has returned and logged
	line := buf.String()
	for _, want := range []string{`msg="audio response"`, "episode=7", "user=3", "file=original", "method=GET", "status=206", `range="bytes=1000-"`, "if_range=true", "bytes=99000", "total=100000", "growing=false", "duration_ms="} {
		if !strings.Contains(line, want) {
			t.Errorf("log line lacks %s: %s", want, line)
		}
	}
	for _, leak := range []string{"secret", "o-7-abc", "token"} {
		if strings.Contains(line, leak) {
			t.Errorf("log line leaks %q: %s", leak, line)
		}
	}
}

func TestFileOf(t *testing.T) {
	cases := []struct {
		audio   string
		growing bool
		status  int
		want    string
	}{
		{"original", false, 200, "original"},
		{"original", true, 206, "stream-through"},
		{"rendition abc", false, 200, "rendition"},
		{"stream", true, 200, "stream"},
		{"", false, 202, "pending"},
		{"", false, 404, "none"},
	}
	for _, c := range cases {
		if got := fileOf(c.audio, c.growing, c.status); got != c.want {
			t.Errorf("fileOf(%q, %v, %d) = %q, want %q", c.audio, c.growing, c.status, got, c.want)
		}
	}
}

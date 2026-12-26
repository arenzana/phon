// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"encoding/binary"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phon/internal/store"
)

// pcm decodes an audio file to 16 kHz mono samples.
func pcm(t *testing.T, path string) []int16 {
	t.Helper()
	b, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-f", "s16le", "-ac", "1", "-ar", "16000", "pipe:1").Output()
	if err != nil {
		t.Fatal(err)
	}
	out := make([]int16, len(b)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(b[i*2:]))
	}
	return out
}

// pitch is a tone's frequency from its zero crossings.
func pitch(x []int16) float64 {
	n := 0
	for i := 1; i < len(x); i++ {
		if (x[i-1] < 0) != (x[i] < 0) {
			n++
		}
	}
	return float64(n) / 2 / (float64(len(x)) / 16000)
}

func TestVoiceClip(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	// 0-10 s a 300 Hz tone, 10-20 s silence, 20-40 s a 900 Hz tone.
	src := filepath.Join(dir, "ep.mp3")
	graph := "sine=f=300:d=10[a];anullsrc=r=44100:cl=mono:d=10[b];sine=f=900:d=20[c];[a][b][c]concat=n=3:v=0:a=1"
	if out, err := exec.Command("ffmpeg", "-v", "error", "-filter_complex", graph, "-ac", "1", "-b:a", "128k", src).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	spans := map[string][][2]float64{
		"s1": {{1, 4}, {21, 23}},
		"s2": {{3, 5}, {25, 28.5}}, // overlaps s1's first span
	}
	clip, got, err := voiceClip(context.Background(), "", src, dir, spans)
	if err != nil {
		t.Fatal(err)
	}
	x := pcm(t, clip)
	if d, want := float64(len(x))/16000, 3+2+2+3.5+3*clipGap; math.Abs(d-want) > 0.05 {
		t.Errorf("clip is %.2f s, want %.2f", d, want)
	}
	for sp, xs := range spans {
		if len(got[sp]) != len(xs) {
			t.Fatalf("%s: %d spans, want %d: %v", sp, len(got[sp]), len(xs), got[sp])
		}
	}
	// Same lengths, and each mapped span holds its own tone.
	check := func(sp string, i int, hz float64) {
		t.Helper()
		o, m := spans[sp][i], got[sp][i]
		if l := m[1] - m[0]; math.Abs(l-(o[1]-o[0])) > 2*clipPad+0.001 {
			t.Errorf("%s[%d]: %.3f s, want %.3f", sp, i, l, o[1]-o[0])
		}
		a, b := int((m[0]+0.1)*16000), int((m[1]-0.1)*16000)
		if p := pitch(x[a:b]); math.Abs(p-hz) > hz*0.05 {
			t.Errorf("%s[%d]: %0.f Hz, want %.0f", sp, i, p, hz)
		}
	}
	check("s1", 0, 300)
	check("s1", 1, 900)
	check("s2", 1, 900)
	m := got["s2"][0] // 3-5 s: 300 Hz
	if p := pitch(x[int((m[0]+0.1)*16000):int((m[1]-0.1)*16000)]); math.Abs(p-300) > 15 {
		t.Errorf("s2[0]: %.0f Hz, want 300", p)
	}
	// The clip is a fraction of the episode.
	a, _ := os.Stat(src)
	b, _ := os.Stat(clip)
	if b.Size()*2 > a.Size() {
		t.Errorf("clip %d bytes, episode %d", b.Size(), a.Size())
	}
}

// A probe that gets no answer in time while this server is uploading to
// that machine means a full link, not a worker gone: busy, not offline.
func TestProbeTimeoutWhileSendingIsBusy(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Write([]byte(`{"ok":true}`))
	}))
	defer slow.Close()
	setWorkers(t, slow.URL+"/v1", slow.URL+"/v1")
	w := NewWorkers(nil)
	w.HTTP = &http.Client{Timeout: 50 * time.Millisecond}
	ctx := context.Background()

	if s := w.Refresh(ctx, WorkerVoz); s.Status != WorkerOffline || s.Error != errNoAnswer {
		t.Fatalf("idle: %+v, want offline", s)
	}
	// An upload to the other worker on the same machine (another port).
	other := strings.Replace(slow.URL, "127.0.0.1:", "127.0.0.1:1", 1) + "/v1"
	done := w.Sending(other)
	if s := w.Refresh(ctx, WorkerVoz); s.Status != WorkerBusy {
		t.Fatalf("while sending: %+v, want busy", s)
	}
	if s := w.Refresh(ctx, WorkerParakeet); !s.Up() {
		t.Fatalf("parakeet while sending: %+v, want up", s)
	}
	done()
	done() // twice is harmless
	if s := w.Refresh(ctx, WorkerVoz); s.Status != WorkerOffline {
		t.Fatalf("after: %+v, want offline", s)
	}

	// A refused connection stays offline even mid-upload.
	setWorkers(t, closedURL(t), closedURL(t))
	done = w.Sending(store.VozURL)
	defer done()
	if s := w.Refresh(ctx, WorkerVoz); s.Status != WorkerOffline {
		t.Fatalf("refused while sending: %+v, want offline", s)
	}
}

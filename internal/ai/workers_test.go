// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/jobs"
	"phon/internal/store"
)

// healthWorkers points both speech workers at a fake that answers /healthz,
// for tests that need the server's workers up.
func healthWorkers(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":true,"busy":false}`))
	}))
	setWorkers(t, srv.URL+"/v1", srv.URL+"/v1")
	t.Cleanup(srv.Close)
}

func setWorkers(t *testing.T, voz, parakeet string) {
	t.Helper()
	oldV, oldP := store.VozURL, store.ParakeetURL
	store.VozURL, store.ParakeetURL = voz, parakeet
	t.Cleanup(func() { store.VozURL, store.ParakeetURL = oldV, oldP })
}

// closedURL is an address where nothing listens.
func closedURL(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return "http://" + addr + "/v1"
}

func audioFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.mp3")
	os.WriteFile(p, []byte("audio"), 0o644)
	return p
}

// fakeSTT is a speech worker: /healthz and /v1/audio/transcriptions.
type fakeSTT struct {
	srv    *httptest.Server
	status atomic.Int32 // the transcription reply's status; 0 = 200
	busy   atomic.Bool
	health atomic.Int32 // /healthz status; 0 = 200
	probes atomic.Int32
	calls  atomic.Int32
}

func newFakeSTT(t *testing.T) *fakeSTT {
	f := &fakeSTT{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			f.probes.Add(1)
			if c := f.health.Load(); c != 0 {
				w.WriteHeader(int(c))
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "busy": f.busy.Load(), "licensed": true, "key_last4": "abcd"})
			return
		}
		f.calls.Add(1)
		io.Copy(io.Discard, r.Body)
		if c := f.status.Load(); c != 0 {
			w.WriteHeader(int(c))
			w.Write([]byte(`{"error":"x"}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"duration": 10, "segments": []map[string]any{{"start": 0, "end": 10, "text": "Hello there."}}})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSTT) url() string { return f.srv.URL + "/v1" }

func TestUnreachableClassification(t *testing.T) {
	ctx := context.Background()
	hc := &http.Client{Timeout: 5 * time.Second}
	path := audioFile(t)
	call := func(base string) error {
		_, err := transcribeFile(ctx, hc, "ffmpeg", base, "", "parakeet", "en", path, sttExtra{})
		return err
	}
	if err := call(closedURL(t)); !isUnreachable(err) {
		t.Errorf("closed port: %v is not unreachable", err)
	}
	if err := call("http://no-such-host.invalid/v1"); !isUnreachable(err) {
		t.Errorf("unknown host: %v is not unreachable", err)
	}
	f := newFakeSTT(t)
	for _, code := range []int{502, 503, 504} {
		f.status.Store(int32(code))
		if err := call(f.url()); !isUnreachable(err) {
			t.Errorf("HTTP %d: %v is not unreachable", code, err)
		}
	}
	for _, code := range []int{400, 500} {
		f.status.Store(int32(code))
		if err := call(f.url()); err == nil || isUnreachable(err) {
			t.Errorf("HTTP %d: %v should be a real failure", code, err)
		}
	}
	f.status.Store(0)
	if err := call(f.url()); err != nil {
		t.Errorf("healthy worker: %v", err)
	}
	// The job's own time limit is not the worker's fault.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := transcribeFile(cctx, hc, "ffmpeg", closedURL(t), "", "parakeet", "en", path, sttExtra{}); err == nil || isUnreachable(err) {
		t.Errorf("cancelled job: %v", err)
	}
	if d := waitFor(time.Now(), time.Now()); d != time.Minute {
		t.Errorf("first wait %v", d)
	}
	now := time.Now()
	if d := waitFor(now.Add(-5*time.Minute), now); d != 5*time.Minute {
		t.Errorf("wait after 5 min offline %v", d)
	}
	if d := waitFor(now.Add(-30*time.Hour), now); d != time.Hour {
		t.Errorf("wait after a day offline %v", d)
	}
}

type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *logBuf) String() string              { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func TestWorkerStatusCacheAndTransitions(t *testing.T) {
	f := newFakeSTT(t)
	setWorkers(t, "", f.url())
	var logs logBuf
	w := NewWorkers(slog.New(slog.NewTextHandler(&logs, nil)))
	now := time.Now()
	w.now = func() time.Time { return now }
	back := make(chan string, 4)
	w.Back = func(n string) { back <- n }
	ctx := context.Background()

	if s := w.Status(ctx, WorkerVoz); s.Status != WorkerOff {
		t.Fatalf("voz without an address: %+v", s)
	}
	s := w.Status(ctx, WorkerParakeet)
	if s.Status != WorkerOnline || s.URLHost != strings.TrimPrefix(f.srv.URL, "http://") || s.CheckedAt == 0 {
		t.Fatalf("first probe: %+v", s)
	}
	// Cached for the TTL.
	f.health.Store(503)
	now = now.Add(10 * time.Second)
	if s := w.Status(ctx, WorkerParakeet); s.Status != WorkerOnline || f.probes.Load() != 1 {
		t.Fatalf("within the TTL: %+v, probes %d", s, f.probes.Load())
	}
	// Then probed again: offline, one WARN however many probes.
	now = now.Add(time.Minute)
	off := w.Status(ctx, WorkerParakeet)
	if off.Status != WorkerOffline || off.Error != "HTTP 503" || off.Since != now.UnixMilli() {
		t.Fatalf("down: %+v", off)
	}
	for i := 0; i < 3; i++ {
		now = now.Add(time.Minute)
		if s := w.Status(ctx, WorkerParakeet); s.Status != WorkerOffline || s.Since != off.Since {
			t.Fatalf("still down: %+v", s)
		}
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 {
		t.Fatalf("%d WARNs:\n%s", n, logs.String())
	}
	// Busy counts as up; the way back logs one INFO and calls Back.
	f.health.Store(0)
	f.busy.Store(true)
	now = now.Add(time.Minute)
	if s := w.Status(ctx, WorkerParakeet); s.Status != WorkerBusy || !s.Up() {
		t.Fatalf("busy: %+v", s)
	}
	select {
	case n := <-back:
		if n != WorkerParakeet {
			t.Fatalf("back: %s", n)
		}
	case <-time.After(time.Second):
		t.Fatal("Back not called")
	}
	f.busy.Store(false)
	if s := w.Refresh(ctx, WorkerParakeet); s.Status != WorkerOnline {
		t.Fatalf("refresh: %+v", s)
	}
	if n := strings.Count(logs.String(), "speech worker is back"); n != 1 {
		t.Fatalf("%d back INFOs:\n%s", n, logs.String())
	}
	// A failed request marks it offline at once; a closed port probes offline fast.
	w.MarkOffline(WorkerParakeet, errUnreachable{err: errors.New("x"), status: 502})
	if s := w.Last(WorkerParakeet); s.Status != WorkerOffline || s.Error != "HTTP 502" {
		t.Fatalf("marked: %+v", s)
	}
	setWorkers(t, closedURL(t), f.url())
	start := time.Now()
	if s := w.Status(ctx, WorkerVoz); s.Status != WorkerOffline || s.Error != "connection refused" {
		t.Fatalf("closed port: %+v", s)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("probe of a closed port took too long")
	}
}

// transcribeEnv is a store with one episode and its audio, and a manager.
func transcribeEnv(t *testing.T) (*store.Store, *Manager, int64) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	show, _, _ := st.EnsureShow("https://example.com/feed")
	u, _ := st.CreateUser("u", false)
	st.Subscribe(u, show, false)
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "Show", Language: "en", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/1.mp3", EnclosureType: "audio/mpeg"},
	}})
	ep := res.NewEpisodes[0]
	st.PutAsset(store.Asset{EpisodeID: ep, Path: audioFile(t), Bytes: 5, SHA256: "x", ContentType: "audio/mpeg", Duration: 10})
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &Manager{Store: st, Jobs: jobs.New(st, log), Log: log}
	m.Register()
	return st, m, ep
}

func TestTranscribeWaitsForOfflineWorkers(t *testing.T) {
	payload := func(ep int64) json.RawMessage { b, _ := json.Marshal(job{Episode: ep, Priority: PrioPlay}); return b }

	// Both down: the job waits (no attempt used), starting at a minute.
	st, m, ep := transcribeEnv(t)
	setWorkers(t, closedURL(t), closedURL(t))
	err := m.runTranscribe(context.Background(), payload(ep))
	d, later := jobs.IsLater(err)
	if !later || d != time.Minute || !errors.Is(err, errWorkersOffline) {
		t.Fatalf("both down: %v (later %v, %v)", err, later, d)
	}
	if _, err := st.Transcript(ep, store.TranscriptSTT); err == nil {
		t.Fatal("a transcript without a worker")
	}
	if !m.serverSTTOffline(context.Background()) || !m.serverSTTOfflineSeen() {
		t.Fatal("not seen as offline")
	}
	// Later on, the wait has grown with the outage.
	m.Workers.now = func() time.Time { return time.Now().Add(20 * time.Minute) }
	if d, _ := jobs.IsLater(m.runTranscribe(context.Background(), payload(ep))); d < 19*time.Minute || d > 21*time.Minute {
		t.Fatalf("after 20 min offline the wait is %v", d)
	}

	// Voz down, Parakeet up: Parakeet does it.
	st, m, ep = transcribeEnv(t)
	pk := newFakeSTT(t)
	setWorkers(t, closedURL(t), pk.url())
	if err := m.runTranscribe(context.Background(), payload(ep)); err != nil {
		t.Fatalf("voz down, parakeet up: %v", err)
	}
	if tr, err := st.Transcript(ep, store.TranscriptSTT); err != nil || tr.Engine != "parakeet" {
		t.Fatalf("transcript %+v %v", tr, err)
	}

	// Voz answers 503 (its proxy, say) and there is no fallback: wait.
	_, m, ep = transcribeEnv(t)
	vz := newFakeSTT(t)
	vz.status.Store(503)
	setWorkers(t, vz.url(), "")
	if _, later := jobs.IsLater(m.runTranscribe(context.Background(), payload(ep))); !later {
		t.Fatal("503 did not wait")
	}
	if s := m.Workers.Last(WorkerVoz); s.Status != WorkerOffline {
		t.Fatalf("voz after a 503: %+v", s)
	}

	// A real failure (500) is an ordinary error: retried, attempts count.
	_, m, ep = transcribeEnv(t)
	vz = newFakeSTT(t)
	vz.status.Store(500)
	setWorkers(t, vz.url(), "")
	err = m.runTranscribe(context.Background(), payload(ep))
	if _, later := jobs.IsLater(err); err == nil || later {
		t.Fatalf("500: %v", err)
	}

	// Voz alone off, Parakeet set: Parakeet is the engine.
	st, m, ep = transcribeEnv(t)
	pk = newFakeSTT(t)
	setWorkers(t, "", pk.url())
	if err := m.runTranscribe(context.Background(), payload(ep)); err != nil {
		t.Fatalf("parakeet alone: %v", err)
	}
	if tr, err := st.Transcript(ep, store.TranscriptSTT); err != nil || tr.Engine != "parakeet" {
		t.Fatalf("parakeet alone: transcript %+v %v", tr, err)
	}
}

// While the server's workers are offline, a played episode goes to devices,
// an offer stays open on play, and the deadline does not hand it back.
func TestEdgeWhileWorkersOffline(t *testing.T) {
	e := newEdgeEnv(t)
	setWorkers(t, closedURL(t), closedURL(t))
	a := asset(t, e.st, e.ep)
	e.register(t, e.alice, "mac-a", "0.7.0")
	if !e.m.edgeFirst(job{Episode: e.ep, Priority: PrioPlay}, a, "en") {
		t.Fatal("played with the workers offline: not offered to devices")
	}
	ej, _ := e.st.LatestEdgeJob(e.ep, EdgeKind)
	if ej.Status != "open" {
		t.Fatalf("offer %s", ej.Status)
	}
	if !e.m.edgeFirst(job{Episode: e.ep, Priority: PrioPlay}, a, "en") {
		t.Fatal("offer withdrawn on play while the workers are offline")
	}
	// Past the deadline: still open, with more time, still offered.
	e.now = e.now.Add(3 * time.Hour)
	e.m.EdgeSweep()
	ej, _ = e.st.LatestEdgeJob(e.ep, EdgeKind)
	if ej.Status != "open" || ej.DeadlineAt <= e.now.UnixMilli() {
		t.Fatalf("after the deadline while offline: %s, deadline in %v", ej.Status, time.Duration(ej.DeadlineAt-e.now.UnixMilli())*time.Millisecond)
	}
	if o, _ := e.st.EdgeOffers(e.alice, "mac-a"); len(o) != 1 {
		t.Fatal("no longer offered to the device")
	}
	// The workers are back: the next sweep after the deadline hands it over.
	healthWorkers(t)
	e.now = e.now.Add(time.Hour)
	e.m.EdgeSweep()
	if ej, _ = e.st.LatestEdgeJob(e.ep, EdgeKind); ej.Status != "fallback" {
		t.Fatalf("workers back: %s", ej.Status)
	}
}

func TestSpeechStatusWorkers(t *testing.T) {
	vz := newFakeSTT(t)
	setWorkers(t, vz.url(), closedURL(t))
	_, m, _ := transcribeEnv(t)
	out := m.SpeechStatus(context.Background())
	ws, _ := out["workers"].([]WorkerStatus)
	if len(ws) != 2 || ws[0].Name != WorkerVoz || ws[0].Status != WorkerOnline || ws[1].Name != WorkerParakeet || ws[1].Status != WorkerOffline {
		t.Fatalf("workers %+v", ws)
	}
	if out["voz_up"] != true || out["server_key"] != true || out["key_last4"] != "abcd" || out["fallback_up"] != false {
		t.Fatalf("speech status %v", out)
	}
	b, _ := json.Marshal(ws[1])
	if !strings.Contains(string(b), `"status":"offline"`) || !strings.Contains(string(b), `"url_host":"127.0.0.1:`) || strings.Contains(string(b), "/v1") {
		t.Fatalf("worker JSON %s", b)
	}
}

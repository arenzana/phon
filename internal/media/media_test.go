// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/jobs"
	"phon/internal/render"
	"phon/internal/store"
)

func TestAudioPipeline(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp3")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=300:duration=20", "-b:a", "64k", src).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	var downloads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.mp3":
			downloads.Add(1)
			w.Header().Set("Content-Type", "audio/mpeg")
			http.ServeFile(w, r, src)
		case "/art.png":
			w.Write(redPNG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(dir, "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	user, _ := st.CreateUser("u", false)
	other, _ := st.CreateUser("o", false)
	show, _, _ := st.EnsureShow(srv.URL + "/feed")
	st.Subscribe(user, show, true)
	st.Subscribe(other, show, true)
	now := time.Now()
	res, err := st.ApplyFetch(show, store.ShowUpdate{Title: "S", ImageURL: srv.URL + "/art.png", Next: now, Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: now, EnclosureURL: srv.URL + "/a.mp3?token=SECRET", EnclosureType: "audio/mpeg"},
		{GUID: "2", Title: "Gone", PublishedAt: now.Add(-time.Hour), EnclosureURL: srv.URL + "/missing.mp3?token=SECRET"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	ep, missing := res.NewEpisodes[0], res.NewEpisodes[1]

	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	runner := jobs.New(st, log)
	var changed atomic.Int32
	m := &Manager{Store: st, Jobs: runner, Renderer: &render.Renderer{}, Client: http.DefaultClient, Dir: filepath.Join(dir, "media"),
		Log: log, Changed: func(...int64) { changed.Add(1) }}
	if err := m.Init(); err != nil {
		t.Fatal(err)
	}
	m.Register()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	getURL := func(u int64, id int64, path, rng string) *http.Response {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		m.Serve(rec, req, u, id)
		return rec.Result()
	}
	get := func(u int64, id int64, rng string) *http.Response { return getURL(u, id, "/audio", rng) }
	// Nothing on disk yet (the runner is not started): a render is queued,
	// playback is served from Phon's copy as it arrives (one fetch, the tee),
	// Range included, and a download is told to come back later.
	r0 := get(user, ep, "bytes=0-99")
	b0, _ := io.ReadAll(r0.Body)
	if r0.StatusCode != http.StatusPartialContent || len(b0) != 100 || r0.Header.Get("X-Wilco-Audio") != "stream" || r0.Header.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("stream before download: %d, %d bytes, %q %q", r0.StatusCode, len(b0), r0.Header.Get("X-Wilco-Audio"), r0.Header.Get("Content-Type"))
	}
	if r := getURL(user, ep, "/audio?download=1", ""); r.StatusCode != http.StatusAccepted {
		t.Fatalf("download before ready: %d", r.StatusCode)
	}
	if r := get(user, missing, ""); r.StatusCode != http.StatusBadGateway {
		t.Fatalf("stream of a missing file: %d", r.StatusCode)
	}
	go runner.Run(ctx)
	deadline := time.Now().Add(60 * time.Second)
	for {
		if s, _ := m.Info(user, ep); s.State == "ready" {
			if s.Rendition.Duration < 19 || s.Rendition.Duration > 21 || s.Rendition.ContentType != "audio/mp4" {
				t.Fatalf("rendition: %+v", s.Rendition)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("render did not finish; logs:\n%s", logs.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Every stored copy is analysed (docs/ARCHITECTURE.md), and a client
	// that applies effects itself gets the original, never a render.
	var an *Analysis
	waitFor(t, func() bool { an, _ = m.AnalysisOf(user, ep, false); return an != nil })
	if a := an.OriginalAnalysis; a.Duration < 19 || a.Duration > 21 || a.Loudness.I > -5 || a.Loudness.I < -40 || a.SampleRate == 0 || a.Channels != 1 ||
		a.Version != render.OriginalVersion || a.Hum == nil || a.Silences == nil || !strings.HasPrefix(an.ETag, `"o-`) {
		t.Fatalf("analysis: %+v etag %q", a, an.ETag)
	}
	if s, _ := m.InfoFor(user, ep, true); s.State != "original" || !s.Analysis || s.Rendition != nil || s.ETag != an.ETag {
		t.Fatalf("device status: %+v", s)
	}
	for _, h := range [][2]string{{"Phon-Effects", "device"}, {"X-Phon-Client", "native"}, {"Wilco-Effects", "device"}, {"X-Wilco-Client", "native"}} {
		dev := httptest.NewRequest("GET", "/audio?download=1", nil)
		dev.Header.Set(h[0], h[1])
		rec := httptest.NewRecorder()
		m.Serve(rec, dev, user, ep)
		if rec.Code != 200 || rec.Header().Get("X-Wilco-Audio") != "original" || rec.Header().Get("ETag") != an.ETag {
			t.Fatalf("device download with %s: %d %q", h[0], rec.Code, rec.Header().Get("X-Wilco-Audio"))
		}
	}
	// ?v=original names the original: never the rendition, even when it is ready.
	if r := getURL(user, ep, "/audio?v=original&download=1", ""); r.StatusCode != 200 || r.Header.Get("X-Wilco-Audio") != "original" {
		t.Fatalf("v=original: %d %q", r.StatusCode, r.Header.Get("X-Wilco-Audio"))
	}
	// Strong ETag and If-Range: the same file resumes, a changed one restarts
	full := get(user, ep, "")
	etag := full.Header.Get("ETag")
	if !strings.HasPrefix(etag, `"r-`) || full.Header.Get("Content-Length") == "" {
		t.Fatalf("validators: etag %q, length %q", etag, full.Header.Get("Content-Length"))
	}
	if s, _ := m.Info(user, ep); s.ETag != etag {
		t.Fatalf("status etag %q, served %q", s.ETag, etag)
	}
	// The standard rendition: its key, no timeline (never trimmed), the
	// silence map, and where sound_processing came from.
	if s, _ := m.Info(user, ep); s.SettingsFrom != "default" || s.Settings == nil || s.Key != render.StandardKey() ||
		s.Rendition.Key != render.StandardKey() || s.Rendition.Timeline != nil || s.Silences == nil || s.SilencesV != render.SilenceMapVersion {
		t.Fatalf("status: %+v", s)
	}
	if b, _ := json.Marshal(func() Status { s, _ := m.Info(user, ep); return s }()); strings.Contains(string(b), `"timeline"`) || !strings.Contains(string(b), `"silences":[`) {
		t.Fatalf("status JSON: %s", b)
	}
	if err := st.UpdateSubscription(other, show, store.SubscriptionPatch{SoundProcessing: store.OptionalJSON{Set: true, Raw: []byte(`true`)}}); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.Info(other, ep); s.SettingsFrom != "show" {
		t.Fatalf("show value: from %q", s.SettingsFrom)
	}
	st.UpdateSubscription(other, show, store.SubscriptionPatch{SoundProcessing: store.OptionalJSON{Set: true, Raw: []byte(`null`)}})
	ifRange := func(v string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/audio", nil)
		req.Header.Set("Range", "bytes=10-19")
		req.Header.Set("If-Range", v)
		m.Serve(rec, req, user, ep)
		return rec.Code
	}
	if c := ifRange(etag); c != http.StatusPartialContent {
		t.Fatalf("If-Range with the current ETag: %d", c)
	}
	if c := ifRange(`"r-old"`); c != http.StatusOK {
		t.Fatalf("If-Range with a stale ETag: %d", c)
	}
	// Range works, and the second user shares the same rendition and download
	r := get(other, ep, "bytes=100-199")
	body, _ := io.ReadAll(r.Body)
	if r.StatusCode != http.StatusPartialContent || len(body) != 100 || !strings.HasPrefix(r.Header.Get("X-Wilco-Audio"), "rendition") {
		t.Fatalf("range: %d, %d bytes, %q", r.StatusCode, len(body), r.Header.Get("X-Wilco-Audio"))
	}
	if downloads.Load() != 1 {
		t.Fatalf("downloaded %d times: the listener's stream and the render must share one fetch", downloads.Load())
	}
	if a, err := st.Asset(ep); err != nil {
		t.Fatal(err)
	} else if b, _ := os.ReadFile(a.Path); len(b) < 100 || !bytes.Equal(b[:100], b0) {
		t.Fatal("the streamed bytes are not Phon's copy")
	}
	if changed.Load() == 0 {
		t.Fatal("no change notification")
	}
	if ev, _ := st.EpisodeFor(user, ep); ev.Duration < 19 {
		t.Fatalf("duration not learnt from the file: %v", ev.Duration)
	}
	// Old audio settings no longer select a rendition: other settings get
	// the same standard copy, and no second render is queued.
	opus := `{"audio":{"codec":"opus","denoise":"off"}}`
	raw := []byte(opus)
	if err := st.UpdateUser(other, store.UserPatch{Settings: (*jsonRaw)(&raw)}); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.Info(other, ep); s.State != "ready" || s.Rendition.Key != render.StandardKey() || s.Rendition.ContentType != "audio/mp4" {
		t.Fatalf("old settings selected a rendition: %+v", s)
	}
	// Processing off for the show: the original, byte for byte.
	st.UpdateSubscription(other, show, store.SubscriptionPatch{SoundProcessing: store.OptionalJSON{Set: true, Raw: []byte(`false`)}})
	if s, _ := m.Info(other, ep); s.State != "original" || s.Processing != "off" || s.Key != "original" || s.Rendition != nil || s.Silences == nil {
		t.Fatalf("processing off: %+v", s)
	}
	if r := get(other, ep, ""); r.Header.Get("X-Wilco-Audio") != "original" || r.StatusCode != 200 {
		t.Fatalf("processing off serves: %d %q", r.StatusCode, r.Header.Get("X-Wilco-Audio"))
	} else if a, _ := st.Asset(ep); true {
		got, _ := io.ReadAll(r.Body)
		want, _ := os.ReadFile(a.Path)
		if !bytes.Equal(got, want) {
			t.Fatal("processing off: not the original's bytes")
		}
	}
	st.UpdateSubscription(other, show, store.SubscriptionPatch{SoundProcessing: store.OptionalJSON{Set: true, Raw: []byte(`null`)}})
	if downloads.Load() != 1 {
		t.Fatalf("re-downloaded: %d", downloads.Load())
	}
	// a missing enclosure fails for good, without leaking the URL
	m.Prepare(user, missing, true)
	waitFor(t, func() bool {
		_, js, _ := st.JobOverview(50)
		for _, j := range js {
			if j.Status == "failed" {
				return true
			}
		}
		return false
	})
	_, js, _ := st.JobOverview(50)
	for _, j := range js {
		if strings.Contains(j.LastError, "SECRET") || strings.Contains(j.Payload, "SECRET") {
			t.Fatalf("token in job record: %+v", j)
		}
	}
	if strings.Contains(logs.String(), "SECRET") {
		t.Fatalf("token in logs:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "hops=0") {
		t.Fatalf("hop count not logged:\n%s", logs.String())
	}
	// failed for good: the status says so (not "preparing"), and Retry queues it again
	if s, _ := m.Info(user, missing); s.State != "failed" || s.Error == "" {
		t.Fatalf("after final failure: %+v", s)
	}
	countJobs := func() int {
		_, js, _ := st.JobOverview(50)
		n := 0
		for _, j := range js {
			if j.Kind == JobAudio && strings.Contains(j.Payload, fmt.Sprintf(`"episode":%d,`, missing)) {
				n++
			}
		}
		return n
	}
	before := countJobs()
	// The worker may claim the retried job and fail it again before Info runs: either is right.
	if s, err := m.Retry(user, missing, false); err != nil || (s.State != "preparing" && s.State != "failed") || countJobs() <= before {
		t.Fatalf("retry: %+v %v (jobs %d -> %d)", s, err, before, countJobs())
	}

	// palette
	m.PaletteFor(show, 0)
	waitFor(t, func() bool { sh, _ := st.SubscribedShow(user, show); return len(sh.Palette) > 0 })

	// pruning: queued audio stays, unqueued audio goes
	st.SetState(user, ep, store.StateQueued, 0)
	if freed := m.PruneTo(0); freed != 0 {
		t.Fatalf("pruned queued audio: %d", freed)
	}
	st.SetState(user, ep, store.StatePlayed, 0)
	if freed := m.PruneTo(0); freed == 0 {
		t.Fatal("nothing pruned")
	}
	left, _ := filepath.Glob(filepath.Join(dir, "media", "*", "*"))
	if len(left) != 0 {
		t.Fatalf("files left after prune: %v", left)
	}
	// per-user storage cap stops new downloads
	st.SetLimits(store.Limits{UserStorageBytes: 1})
	st.SetState(user, ep, store.StateQueued, 0)
	st.SetState(other, ep, store.StateQueued, 0)
	m.Prepare(other, ep, true)
	waitFor(t, func() bool { s, _ := m.Info(other, ep); return s.State == "ready" })
	if n, _ := st.UserAudioBytes(user); n == 0 {
		t.Fatal("user storage not counted")
	}
	st.SetState(user, missing, store.StateQueued, 0)
	_ = os.Remove
}

type jsonRaw = jsonRawMessage

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 600; i++ {
		if ok() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("timed out")
}

// A user only on the native app (every recent client applies effects
// itself) gets the download and analysis ahead, but no render.
func TestNoRenderAheadForDeviceClients(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	native, _ := st.CreateUser("n", false)
	web, _ := st.CreateUser("w", false)
	fresh, _ := st.CreateUser("f", false)
	st.SeenDevice(native, "iphone-1", "device")
	st.SeenDevice(web, "iphone-2", "device")
	st.SeenDevice(web, "browser-1", "server")
	if st.WantsRenders(native) || !st.WantsRenders(web) || !st.WantsRenders(fresh) {
		t.Fatalf("wants renders: native %v web %v fresh %v", st.WantsRenders(native), st.WantsRenders(web), st.WantsRenders(fresh))
	}
	show, _, _ := st.EnsureShow("https://example.com/feed")
	for _, u := range []int64{native, web} {
		st.Subscribe(u, show, true)
	}
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "S", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/a.mp3", EnclosureType: "audio/mpeg"}}})
	ep := res.NewEpisodes[0]
	m := &Manager{Store: st, Jobs: jobs.New(st, slog.New(slog.NewTextHandler(io.Discard, nil))), Renderer: &render.Renderer{},
		Client: http.DefaultClient, Dir: filepath.Join(dir, "media"), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	m.Register()
	count := func(kind string) int {
		_, js, _ := st.JobOverview(50)
		n := 0
		for _, j := range js {
			if j.Kind == kind {
				n++
			}
		}
		return n
	}
	if err := m.PrepareAt(native, ep, PrioNew); err != nil {
		t.Fatal(err)
	}
	if count(JobAnalysis) != 1 || count(JobAudio) != 0 {
		t.Fatalf("native: %d analysis, %d render jobs", count(JobAnalysis), count(JobAudio))
	}
	if err := m.PrepareAt(web, ep, PrioNew); err != nil {
		t.Fatal(err)
	}
	if count(JobAnalysis) != 1 || count(JobAudio) != 0 {
		t.Fatalf("web, before the download: %d analysis, %d render jobs", count(JobAnalysis), count(JobAudio))
	}
	// The native app asking for status does not start a render either.
	if s, err := m.InfoFor(native, ep, true); err != nil || s.State != "preparing" || s.Analysis {
		t.Fatalf("device status: %+v %v", s, err)
	}
	if count(JobAudio) != 0 {
		t.Fatalf("a device status started a render")
	}
	// The download is stored: the render follows, once, for the web user.
	m.Init()
	p := filepath.Join(dir, "media", "assets", "1.mp3")
	os.WriteFile(p, []byte("x"), 0o600)
	st.PutAsset(store.Asset{EpisodeID: ep, Path: p, Bytes: 1, SHA256: "h", ContentType: "audio/mpeg"})
	m.renderAfterDownload(ep)
	m.renderAfterDownload(ep)
	if count(JobAudio) != 1 {
		t.Fatalf("web, after the download: %d render jobs", count(JobAudio))
	}
}

func TestWordSpansInRenders(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, _ := st.CreateUser("u", false)
	show, _, _ := st.EnsureShow("https://example.com/feed")
	st.Subscribe(u, show, true)
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "S", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/a.mp3"}}})
	ep := res.NewEpisodes[0]
	st.SetState(u, ep, store.StateQueued, 0)
	var notified []int64
	st.EpisodeChanged = func(us ...int64) { notified = append(notified, us...) }
	m := &Manager{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if e, _ := st.EpisodeFor(u, ep); e.ProfanityCount != nil {
		t.Fatalf("count before a transcript: %v", *e.ProfanityCount)
	}
	segs := `[{"start":0,"end":3,"text":"Hey Siri, this is shit.","words":[{"word":"Hey","start":0,"end":0.3},{"word":"Siri,","start":0.3,"end":0.7},{"word":"this","start":1,"end":1.2},{"word":"is","start":1.2,"end":1.4},{"word":"shit.","start":1.4,"end":1.8}]}]`
	if err := st.PutTranscript(ep, store.TranscriptSTT, "voz", "en", []byte(segs)); err != nil {
		t.Fatal(err)
	}
	if e, _ := st.EpisodeFor(u, ep); e.ProfanityCount == nil || *e.ProfanityCount != 1 || len(notified) != 1 {
		t.Fatalf("count %v, notified %v", e.ProfanityCount, notified)
	}
	if sp := m.WordSpans(u, ep); len(sp) != 2 {
		t.Fatalf("word spans: %+v", sp)
	}
}

// Sound processing off means the original: no render is queued or served,
// and the status says so (processing "off", key "original"). The old audio
// settings do not matter either way, and a show's null value follows the
// default.
func TestNoRenderWhenProcessingOff(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	off, _ := st.CreateUser("off", false)
	on, _ := st.CreateUser("on", false)
	allOff := json.RawMessage(`{"audio":{"hum":"off","rumble":0,"denoise":"off","clarity":false,"deess":false,"compress":false,"mono":false,"trim":false,"loudness":0,"bleep":"off","codec":"aac","bitrate":"64k"}}`)
	if err := st.UpdateUser(on, store.UserPatch{Settings: &allOff}); err != nil {
		t.Fatal(err) // old settings all off, but sound processing on (the default)
	}
	setSound(t, st, off, `{"sound_processing":false}`)
	show, _, _ := st.EnsureShow("https://example.com/feed")
	st.Subscribe(off, show, true)
	st.Subscribe(on, show, true)
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "S", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/a.mp3", EnclosureType: "audio/mpeg"}}})
	ep := res.NewEpisodes[0]
	m := &Manager{Store: st, Jobs: jobs.New(st, slog.New(slog.NewTextHandler(io.Discard, nil))), Renderer: &render.Renderer{},
		Client: http.DefaultClient, Dir: filepath.Join(dir, "media"), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	m.Register()
	renders := func() int {
		_, js, _ := st.JobOverview(50)
		n := 0
		for _, j := range js {
			if j.Kind == JobAudio {
				n++
			}
		}
		return n
	}
	if err := m.PrepareAt(off, ep, PrioNew); err != nil {
		t.Fatal(err)
	}
	s, err := m.Info(off, ep)
	if err != nil || s.State != "preparing" || s.Processing != "off" || s.Key != "original" || s.Rendition != nil {
		t.Fatalf("status with processing off: %+v %v", s, err)
	}
	if _, err := m.Retry(off, ep, false); err != nil {
		t.Fatal(err)
	}
	if n := renders(); n != 0 {
		t.Fatalf("processing off queued %d renders", n)
	}
	// A show value wins over the default; null follows the default again.
	st.UpdateSubscription(off, show, store.SubscriptionPatch{SoundProcessing: store.OptionalJSON{Set: true, Raw: []byte(`true`)}})
	if s, _ := m.Info(off, ep); s.Processing != "" || s.Key != render.StandardKey() || s.SettingsFrom != "show" {
		t.Fatalf("show on over a default off: %+v", s)
	}
	st.UpdateSubscription(off, show, store.SubscriptionPatch{SoundProcessing: store.OptionalJSON{Set: true, Raw: []byte(`null`)}})
	if s, _ := m.Info(off, ep); s.Processing != "off" || s.SettingsFrom != "user" {
		t.Fatalf("show null: %+v", s)
	}
	// Processing on (the default) renders the standard chain, whatever the
	// old settings say.
	if s, _ := m.Info(on, ep); s.Processing != "" || s.Key != render.StandardKey() {
		t.Fatalf("status with processing on: %+v", s)
	}
	if n := renders(); n != 1 {
		t.Fatalf("processing on: %d renders", n)
	}
}

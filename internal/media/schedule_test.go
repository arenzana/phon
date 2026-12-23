// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"phon/internal/jobs"
	"phon/internal/render"
	"phon/internal/store"
)

func scheduleFixture(t *testing.T, users ...string) (*store.Store, *Manager, int64, []int64) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	show, _, _ := st.EnsureShow("https://example.com/feed")
	var ids []int64
	for _, name := range users {
		u, _ := st.CreateUser(name, false)
		st.Subscribe(u, show, true)
		ids = append(ids, u)
	}
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "S", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/a.mp3", EnclosureType: "audio/mpeg"}}})
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &Manager{Store: st, Jobs: jobs.New(st, log), Renderer: &render.Renderer{}, Client: http.DefaultClient,
		Dir: filepath.Join(dir, "media"), Log: log}
	if err := m.Init(); err != nil {
		t.Fatal(err)
	}
	m.Register()
	return st, m, res.NewEpisodes[0], ids
}

func setAudio(t *testing.T, st *store.Store, user int64, audio string) {
	t.Helper()
	raw := json.RawMessage(`{"audio":` + audio + `}`)
	if err := st.UpdateUser(user, store.UserPatch{Settings: &raw}); err != nil {
		t.Fatal(err)
	}
}

// setSound patches a user's default sound settings (settings_patch).
func setSound(t *testing.T, st *store.Store, user int64, patch string) {
	t.Helper()
	raw := json.RawMessage(patch)
	if err := st.UpdateUser(user, store.UserPatch{SettingsPatch: &raw}); err != nil {
		t.Fatal(err)
	}
}

// A standard render nobody wants any more (everyone who has the episode
// turned sound processing off) is skipped when it runs; one another
// listener of the episode still wants is kept.
func TestObsoleteRenders(t *testing.T) {
	st, m, ep, us := scheduleFixture(t, "a", "b")
	a, b := us[0], us[1]
	for _, u := range us {
		st.SetState(u, ep, store.StateQueued, 0)
	}
	k := render.StandardKey()
	job := audioJob{Episode: ep, User: a}
	if m.obsolete(job) {
		t.Fatal("the requester still wants it")
	}
	if m.obsolete(audioJob{Episode: ep}) {
		t.Fatal("a job for nobody in particular is always kept")
	}

	setSound(t, st, a, `{"sound_processing":false}`)
	if m.obsolete(job) {
		t.Fatal("b still has processing on: kept")
	}
	setSound(t, st, b, `{"sound_processing":false}`)
	if !m.obsolete(job) {
		t.Fatal("nobody wants it: skipped")
	}
	// b turns it on again, but no longer has the episode queued or prepared.
	setSound(t, st, b, `{"sound_processing":true}`)
	st.SetState(b, ep, store.StateDismissed, 0)
	if !m.obsolete(job) {
		t.Fatal("b does not have the episode queued: skipped")
	}
	// The old audio settings no longer matter.
	setAudio(t, st, a, `{"deess":false}`)
	setSound(t, st, a, `{"sound_processing":false}`)
	if !m.obsolete(job) {
		t.Fatal("old settings selected a render")
	}
	// An old job (with its settings) is the same job.
	old := audioJob{Episode: ep, User: a, Settings: &render.Settings{Hum: "off", Mono: true}}

	// Run it: done at once, without downloading anything (the enclosure
	// address does not exist) and without a rendition.
	payload, _ := json.Marshal(old)
	if err := m.runAudio(context.Background(), payload); err != nil {
		t.Fatalf("obsolete run: %v", err)
	}
	if _, err := st.Rendition(ep, k); err == nil {
		t.Fatal("an obsolete job made a rendition")
	}
	if _, err := st.Asset(ep); err == nil {
		t.Fatal("an obsolete job downloaded the episode")
	}
}

func audioJobs(st *store.Store) []store.JobInfo {
	_, js, _ := st.JobOverview(50)
	var out []store.JobInfo
	for _, j := range js {
		if j.Kind == JobAudio {
			out = append(out, j)
		}
	}
	return out
}

// A status call for a download ahead (?background=1) queues the render as
// backlog; a play raises it. A status call carrying the native marker
// (DeviceEffects) starts no render, background or not.
func TestStatusRenderPriority(t *testing.T) {
	st, m, ep, us := scheduleFixture(t, "web", "web2")
	web, web2 := us[0], us[1]

	for _, background := range []bool{false, true} {
		if _, err := m.InfoAt(web, ep, true, background); err != nil {
			t.Fatal(err)
		}
	}
	if js := audioJobs(st); len(js) != 0 {
		t.Fatalf("a status with the native marker queued %d renders", len(js))
	}

	if _, err := m.InfoAt(web, ep, false, true); err != nil {
		t.Fatal(err)
	}
	js := audioJobs(st)
	if len(js) != 1 || js[0].Priority != PrioBacklog {
		t.Fatalf("background status: %+v", js)
	}
	if _, err := m.InfoAt(web, ep, false, false); err != nil {
		t.Fatal(err)
	}
	if js := audioJobs(st); len(js) != 1 || js[0].Priority != PrioPlay {
		t.Fatalf("a play raises the queued render: %+v", js)
	}

	// Another user, with other old audio settings: still the one standard
	// render per episode, not a second job.
	setAudio(t, st, web2, `{"deess":false}`)
	if _, err := m.InfoAt(web2, ep, false, true); err != nil {
		t.Fatal(err)
	}
	if js := audioJobs(st); len(js) != 1 || js[0].Priority != PrioPlay {
		t.Fatalf("second user's background status: %+v", js)
	}
}

// Register keeps one render and one analysis worker for plays.
func TestPlayWorkers(t *testing.T) {
	_, m, _, _ := scheduleFixture(t)
	if total, reserved := m.Jobs.Workers(JobAudio); total != 3 || reserved != 1 {
		t.Fatalf("audio: %d workers, %d for plays", total, reserved)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m2 := &Manager{Jobs: jobs.New(nil, log), AudioWorkers: 4, AnalysisWorkers: 1}
	m2.Register()
	if total, reserved := m2.Jobs.Workers(JobAudio); total != 5 || reserved != 1 {
		t.Fatalf("audio: %d workers, %d for plays", total, reserved)
	}
	if total, reserved := m2.Jobs.Workers(JobAnalysis); total != 2 || reserved != 1 {
		t.Fatalf("analysis: %d workers, %d for plays", total, reserved)
	}
}

// The standard rendition is queued after the download only for someone who
// has the episode (Inbox, Queue or prepared), plays on the web and has
// sound processing on for the show; and once per episode.
func TestStandardRenderGating(t *testing.T) {
	st, m, ep, us := scheduleFixture(t, "web", "native", "off")
	web, native, off := us[0], us[1], us[2]
	st.SeenDevice(web, "browser", "server")
	st.SeenDevice(native, "iphone", "device")
	st.SeenDevice(off, "browser-2", "server")
	setSound(t, st, off, `{"sound_processing":false}`)
	for _, u := range us {
		if e, _ := st.EpisodeFor(u, ep); e.State != "inbox" {
			t.Fatalf("fixture: user %d has the episode as %q", u, e.State)
		}
	}
	p := filepath.Join(m.Dir, "assets", "1.mp3")
	os.WriteFile(p, []byte("x"), 0o600)
	st.PutAsset(store.Asset{EpisodeID: ep, Path: p, Bytes: 1, SHA256: "h", ContentType: "audio/mpeg"})

	// The web user turned it off for this show; the others are native only or off.
	st.UpdateSubscription(web, show(t, st, ep), store.SubscriptionPatch{SoundProcessing: store.OptionalJSON{Set: true, Raw: []byte(`false`)}})
	m.renderAfterDownload(ep)
	if js := audioJobs(st); len(js) != 0 {
		t.Fatalf("nobody on the web with processing on: %d renders", len(js))
	}
	// Back to the default (on), but the episode is dismissed: not wanted.
	st.UpdateSubscription(web, show(t, st, ep), store.SubscriptionPatch{SoundProcessing: store.OptionalJSON{Set: true, Raw: []byte(`null`)}})
	st.SetState(web, ep, store.StateDismissed, 0)
	m.renderAfterDownload(ep)
	if js := audioJobs(st); len(js) != 0 {
		t.Fatalf("dismissed: %d renders", len(js))
	}
	st.SetState(web, ep, store.StateQueued, 0)
	m.renderAfterDownload(ep)
	m.renderAfterDownload(ep)
	if err := m.PrepareAt(web, ep, PrioNew); err != nil {
		t.Fatal(err)
	}
	if js := audioJobs(st); len(js) != 1 || js[0].Priority != PrioNew {
		t.Fatalf("web, processing on: %+v", js)
	}
	// The native user's prepare never queues one.
	if err := m.PrepareAt(native, ep, PrioPlay); err != nil {
		t.Fatal(err)
	}
	if js := audioJobs(st); len(js) != 1 || js[0].Priority != PrioNew {
		t.Fatalf("native prepare: %+v", js)
	}
}

func show(t *testing.T, st *store.Store, ep int64) int64 {
	t.Helper()
	users, _ := st.EpisodeListeners(ep)
	e, err := st.EpisodeFor(users[0], ep)
	if err != nil {
		t.Fatal(err)
	}
	return e.ShowID
}

// The analysis job, once the original is stored and analysed, queues the
// standard rendition for a web listener with processing on: ready before
// the first tap.
func TestAnalysisQueuesStandardRender(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	st, m, ep, us := scheduleFixture(t, "web")
	st.SeenDevice(us[0], "browser", "server")
	p := filepath.Join(m.Dir, "assets", "1.mp3")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=300:duration=3", "-b:a", "64k", p).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	st.PutAsset(store.Asset{EpisodeID: ep, Path: p, Bytes: 1, SHA256: "h", ContentType: "audio/mpeg"})
	payload, _ := json.Marshal(analysisJob{Episode: ep, User: us[0]})
	if err := m.runAnalysis(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if js := audioJobs(st); len(js) != 1 || js[0].Priority != PrioNew {
		t.Fatalf("after the analysis: %+v", js)
	}
}

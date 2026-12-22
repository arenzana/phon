// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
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

// A render whose settings nobody resolves to any more is skipped when it
// runs; one that another listener of the episode still wants is kept.
func TestObsoleteRenders(t *testing.T) {
	st, m, ep, us := scheduleFixture(t, "a", "b")
	a, b := us[0], us[1]
	for _, u := range us {
		st.SetState(u, ep, store.StateQueued, 0)
	}
	def := render.DefaultSettings()
	k := m.key(ep, def)
	job := audioJob{Episode: ep, User: a, Settings: def}
	if m.obsolete(job, k) {
		t.Fatal("the requester still wants it")
	}
	if m.obsolete(audioJob{Episode: ep, Settings: def}, k) {
		t.Fatal("a job for nobody in particular is always kept")
	}

	setAudio(t, st, a, `{"deess":false}`)
	if m.obsolete(job, k) {
		t.Fatal("b still resolves to the key: kept")
	}
	setAudio(t, st, b, `{"clarity":false}`)
	if !m.obsolete(job, k) {
		t.Fatal("nobody wants the key: skipped")
	}
	// b takes the default again, but no longer has the episode queued or prepared.
	setAudio(t, st, b, `{}`)
	st.SetState(b, ep, store.StateDismissed, 0)
	if !m.obsolete(job, k) {
		t.Fatal("b does not have the episode queued: skipped")
	}
	// Processing off is not the key either.
	setAudio(t, st, a, `{"hum":"off","rumble":0,"denoise":"off","clarity":false,"deess":false,"compress":false,"mono":false,"trim":false,"loudness":0,"bleep":"off"}`)
	if !m.obsolete(job, k) {
		t.Fatal("processing off: skipped")
	}

	// Run it: done at once, without downloading anything (the enclosure
	// address does not exist) and without a rendition.
	payload, _ := json.Marshal(job)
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

	// Another user's own settings: a background status never queues at play priority.
	setAudio(t, st, web2, `{"deess":false}`)
	if _, err := m.InfoAt(web2, ep, false, true); err != nil {
		t.Fatal(err)
	}
	var low int
	for _, j := range audioJobs(st) {
		if j.Priority == PrioBacklog {
			low++
		}
	}
	if low != 1 {
		t.Fatalf("second user's background render: %+v", audioJobs(st))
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

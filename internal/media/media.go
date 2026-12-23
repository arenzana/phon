// SPDX-License-Identifier: AGPL-3.0-or-later

// Package media holds the audio: it downloads each episode once, renders it
// to the listener's settings, serves it with Range support, and keeps the
// disk within the admin's limits. Skipping is done by the player, so one
// rendition serves every user with the same audio settings.
package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"phon/internal/ua"
	"strconv"
	"strings"
	"sync"
	"time"

	"phon/internal/audiolog"
	"phon/internal/jobs"
	"phon/internal/palette"
	"phon/internal/render"
	"phon/internal/store"
	"phon/internal/wire"
)

const (
	JobAudio   = "audio"
	JobPalette = "palette"

	maxAudioBytes = 2 << 30
)

// ErrStorageLimit means the user's storage cap stops new downloads.
var ErrStorageLimit = errors.New("storage limit reached")

// Manager owns the files under Dir.
type Manager struct {
	wc     wordCache
	fillMu sync.Mutex
	fills  map[int64]*fill // enclosure downloads in progress (fill.go)

	Store    *store.Store
	Jobs     *jobs.Runner
	Renderer *render.Renderer
	Client   *http.Client // must refuse non-public addresses (safehttp)
	Dir      string
	Log      *slog.Logger
	// Changed tells users their data changed (audio became ready).
	Changed func(users ...int64)
	// AudioReady, when set, is called instead of Changed when an episode's
	// audio becomes playable for a user: state "original" or "ready" (key = rendition).
	AudioReady func(user, episode int64, state, key string)
	// Progress, when set, hears how far an episode's download is (0..1),
	// at most every second or so.
	Progress func(episode int64, done float64)
	// AssetReady, when set, is called once Phon's copy of an episode is
	// stored (ad detection runs on it).
	AssetReady func(episode int64)
	// AudioWorkers and AnalysisWorkers are how many renders and analyses
	// (downloads included) run at once for backlog work; 0 means 2. Register
	// adds one more worker of each, kept for play-priority jobs (PrioPlay).
	AudioWorkers, AnalysisWorkers int
}

type audioJob struct {
	Episode  int64           `json:"episode"`
	User     int64           `json:"user"` // who asked; 0 = nobody in particular
	Settings render.Settings `json:"settings"`
}

type paletteJob struct {
	Show    int64 `json:"show,omitempty"`
	Episode int64 `json:"episode,omitempty"`
}

// Register installs the job handlers. Renders and analyses each get one
// worker that takes only play-priority jobs, so someone pressing play never
// waits behind a running backlog.
func (m *Manager) Register() {
	workers := func(n int) int {
		if n <= 0 {
			return 2
		}
		return n
	}
	m.Jobs.Handle(JobAudio, workers(m.AudioWorkers), 45*time.Minute, m.runAudio)
	m.Jobs.Reserve(JobAudio, 1, PrioPlay)
	m.Jobs.Handle(JobAnalysis, workers(m.AnalysisWorkers), 20*time.Minute, m.runAnalysis)
	m.Jobs.Reserve(JobAnalysis, 1, PrioPlay)
	m.Jobs.Handle(JobPalette, 2, 2*time.Minute, m.runPalette)
}

// Settings resolves a user's audio settings for an episode: defaults, then
// the user's own, then the show's override.
func (m *Manager) Settings(userID, episodeID int64) (render.Settings, error) {
	s, _, err := m.settingsFrom(userID, episodeID)
	return s, err
}

// settingsFrom also says which layer decided: "show" (the subscription's
// audio override), "user" (the user's default) or "default" (the server's).
func (m *Manager) settingsFrom(userID, episodeID int64) (render.Settings, string, error) {
	s := render.DefaultSettings()
	from := "default"
	userDefault, showOverride, err := m.Store.AudioSettings(userID, episodeID)
	if err != nil {
		return s, from, err
	}
	for i, layer := range []string{userDefault, showOverride} {
		if layer == "" {
			continue
		}
		next := s
		if json.Unmarshal([]byte(layer), &next) == nil && next.Validate() == nil {
			s = next
			from = [...]string{"user", "show"}[i]
		}
	}
	return s, from, nil
}

// Job priorities (higher runs first; an already queued job is raised, never lowered).
const (
	PrioPlay    = 100 // someone is waiting to hear it
	PrioNew     = 80  // a new episode, just announced (Podping) or found by a poll
	PrioBacklog = 10  // everything else: queued older episodes, settings changes
)

// Prepare queues the render of an episode for a user. urgent is for audio
// someone is waiting to hear.
func (m *Manager) Prepare(userID, episodeID int64, urgent bool) error {
	prio := PrioBacklog
	if urgent {
		prio = PrioPlay
	}
	return m.PrepareAt(userID, episodeID, prio)
}

// PrepareAt queues the download and analysis at a priority (PrioPlay,
// PrioNew, PrioBacklog), and the render only for a user who has a client
// that plays renders (the web app): docs/ARCHITECTURE.md.
func (m *Manager) PrepareAt(userID, episodeID int64, prio int) error {
	if err := m.QueueAnalysis(userID, episodeID, prio); err != nil {
		return err
	}
	if !m.Store.WantsRenders(userID) {
		return nil
	}
	return m.prepareRender(userID, episodeID, prio)
}

// prepareRender queues the render of the user's settings.
func (m *Manager) prepareRender(userID, episodeID int64, prio int) error {
	s, err := m.Settings(userID, episodeID)
	if err != nil {
		return err
	}
	if s.Unprocessed() {
		return nil // the original is what they hear: nothing to render
	}
	if _, err := m.Store.Rendition(episodeID, m.key(episodeID, s)); err == nil {
		return nil
	}
	dedupe := fmt.Sprintf("audio:%d:%s", episodeID, m.key(episodeID, s))
	// A render that failed for good (every attempt used) stays failed until
	// someone asks again (Retry) or for a day, so the player can say so
	// instead of waiting forever.
	if reason, failed := m.Store.RecentFailure(dedupe, time.Now().Add(-24*time.Hour)); failed {
		return &FailedError{Reason: reason}
	}
	return m.enqueue(userID, episodeID, s, dedupe, prio)
}

// Retry queues an episode's audio again after it failed for good.
func (m *Manager) Retry(userID, episodeID int64, onDevice bool) (Status, error) {
	if onDevice {
		return m.InfoFor(userID, episodeID, true)
	}
	s, err := m.Settings(userID, episodeID)
	if err != nil {
		return Status{}, err
	}
	if s.Unprocessed() {
		return m.InfoFor(userID, episodeID, false)
	}
	if _, err := m.Store.Rendition(episodeID, m.key(episodeID, s)); err != nil {
		if err := m.enqueue(userID, episodeID, s, fmt.Sprintf("audio:%d:%s", episodeID, m.key(episodeID, s)), PrioPlay); err != nil {
			return Status{}, err
		}
	}
	return m.Info(userID, episodeID)
}

func (m *Manager) enqueue(userID, episodeID int64, s render.Settings, dedupe string, prio int) error {
	return m.Jobs.Enqueue(JobAudio, audioJob{Episode: episodeID, User: userID, Settings: s},
		store.JobOptions{Dedupe: dedupe, Priority: prio, MaxAttempts: 4})
}

func (m *Manager) ready(user, episode int64, state, key string) {
	if user == 0 {
		return
	}
	if m.AudioReady != nil {
		m.AudioReady(user, episode, state, key)
	} else if m.Changed != nil {
		m.Changed(user)
	}
}

// Strong validators: a rendition is named by its key (settings) and the
// episode; the original by its content hash.
func renditionETag(r store.Rendition) string {
	return fmt.Sprintf(`"r-%d-%s-%d"`, r.EpisodeID, r.Key, r.Bytes)
}
func assetETag(a store.Asset) string {
	if a.Token != "" {
		return tokenETag(a.EpisodeID, a.Token)
	}
	h := a.SHA256
	if len(h) > 16 {
		h = h[:16]
	}
	return fmt.Sprintf(`"o-%d-%s"`, a.EpisodeID, h)
}

// FailedError says an episode's audio could not be prepared recently.
type FailedError struct{ Reason string }

func (e *FailedError) Error() string { return "audio could not be prepared: " + e.Reason }

// PaletteFor queues palette extraction for a show or an episode's artwork.
func (m *Manager) PaletteFor(showID, episodeID int64) {
	dedupe := fmt.Sprintf("palette:%d:%d", showID, episodeID)
	if err := m.Jobs.Enqueue(JobPalette, paletteJob{Show: showID, Episode: episodeID}, store.JobOptions{Dedupe: dedupe, MaxAttempts: 3}); err != nil {
		m.Log.Error("queue palette", "err", err)
	}
}

// Status is what the player needs to know about an episode's audio.
type Status struct {
	State     string           `json:"state"`               // ready | preparing | original | failed
	Error     string           `json:"error,omitempty"`     // when failed: why
	Rendition *store.Rendition `json:"rendition,omitempty"` // when ready: duration and the timeline map
	// ETag is the strong validator /audio sends for this file (ready or
	// original), so a background download can resume with If-Range.
	ETag string `json:"etag,omitempty"`
	// Settings are the audio settings the user's rendition is (or will be)
	// made with, Key their rendition key, and SettingsFrom where they came
	// from: "show" (the subscription's override: the Sound panel edits that),
	// "user" (the user's default) or "default".
	Settings     *render.Settings `json:"settings,omitempty"`
	Key          string           `json:"key,omitempty"`
	SettingsFrom string           `json:"settings_from,omitempty"`
	// Pending lists the preparation steps not done yet, in order: download,
	// analysis, transcript, speakers, chapters, ads. [] when nothing waits.
	Pending []string `json:"pending"`
	// Protection is the state of wake-word protection and bleeping in the
	// user's rendition: "off", "waiting" (no word-timed transcript yet) or
	// "on".
	Protection string `json:"protection,omitempty"`
	// Analysis is true once the original's analysis exists
	// (GET /api/episodes/{id}/analysis).
	Analysis bool `json:"analysis,omitempty"`
	// Processing is "off" when the user's settings ask for no processing
	// at all (render.Settings.Unprocessed): the original is the final audio,
	// no rendition will come, and Key is "original".
	Processing string `json:"processing,omitempty"`
	// Fetch is the server's download from the publisher while it runs:
	// bytes so far and the total (-1 when the publisher did not say).
	Fetch *FetchProgress `json:"fetch,omitempty"`
}

// FetchProgress is a fetch in progress (Status.Fetch).
type FetchProgress struct {
	Bytes int64 `json:"bytes"`
	Total int64 `json:"total"`
}

// fetching reports a fetch in progress without starting one.
func (m *Manager) fetching(episodeID int64) *FetchProgress {
	m.fillMu.Lock()
	f := m.fills[episodeID]
	m.fillMu.Unlock()
	if f == nil {
		return nil
	}
	written, total, done, _, _ := f.state()
	if done {
		return nil
	}
	return &FetchProgress{Bytes: written, Total: total}
}

// Info reports the audio state for a client that plays renders (the web
// app), and gets a render going if needed.
func (m *Manager) Info(userID, episodeID int64) (Status, error) {
	return m.InfoFor(userID, episodeID, false)
}

// InfoFor reports the audio state. A client that applies effects itself
// (onDevice) never starts a render: it gets the original ("original" once
// the server has it, else "preparing") and the analysis state.
func (m *Manager) InfoFor(userID, episodeID int64, onDevice bool) (Status, error) {
	return m.InfoAt(userID, episodeID, onDevice, false)
}

// InfoAt is InfoFor for a download ahead of time when background is set
// (`/audio/status?background=1`): a render it starts is queued as backlog
// (PrioBacklog), not as a play.
func (m *Manager) InfoAt(userID, episodeID int64, onDevice, background bool) (Status, error) {
	var st Status
	var err error
	prio := PrioPlay
	if background {
		prio = PrioBacklog
	}
	if onDevice {
		st, err = m.deviceInfo(userID, episodeID)
	} else {
		st, err = m.info(userID, episodeID, prio)
	}
	if err == nil {
		_, _, st.Analysis = m.analysisFor(episodeID)
		st.Pending = m.Store.PendingSteps(episodeID)
		if st.State == "preparing" {
			st.Pending = append([]string{"download"}, st.Pending...)
			st.Fetch = m.fetching(episodeID)
		}
	}
	if err == nil {
		if s, from, e := m.settingsFrom(userID, episodeID); e == nil {
			st.Settings, st.Key, st.SettingsFrom = &s, m.key(episodeID, s), from
			st.Protection = m.protection(episodeID, s)
			if s.Unprocessed() {
				st.Key, st.Processing = "original", "off"
			}
		}
	}
	return st, err
}

func (m *Manager) deviceInfo(userID, episodeID int64) (Status, error) {
	if _, err := m.Settings(userID, episodeID); err != nil {
		return Status{}, err
	}
	_, asset, ok := m.analysisFor(episodeID)
	if !ok {
		if err := m.QueueAnalysis(userID, episodeID, PrioPlay); err != nil {
			return Status{}, err
		}
	}
	st := Status{State: "preparing", Analysis: ok}
	if asset.Path != "" {
		if _, err := os.Stat(asset.Path); err == nil {
			st.State, st.ETag = "original", assetETag(asset)
		}
	}
	return st, nil
}

// info reports the state for a client that plays renders, and queues the
// render at prio when it is missing.
func (m *Manager) info(userID, episodeID int64, prio int) (Status, error) {
	s, err := m.Settings(userID, episodeID)
	if err != nil {
		return Status{}, err
	}
	if s.Unprocessed() {
		// Nothing to apply: the original, exactly as for a client that
		// applies effects itself (it gets the download going too).
		return m.deviceInfo(userID, episodeID)
	}
	if r, err := m.Store.Rendition(episodeID, m.key(episodeID, s)); err == nil {
		return Status{State: "ready", Rendition: &r, ETag: renditionETag(r)}, nil
	}
	if err := m.prepareRender(userID, episodeID, prio); err != nil {
		var f *FailedError
		if !errors.As(err, &f) {
			return Status{}, err
		}
		if a, err := m.Store.Asset(episodeID); err == nil {
			// The download is fine; only the render failed. Error says so: an
			// automatic download takes the original now instead of waiting.
			return Status{State: "original", ETag: assetETag(a), Error: f.Reason}, nil
		}
		return Status{State: "failed", Error: f.Reason}, nil
	}
	if a, err := m.Store.Asset(episodeID); err == nil {
		return Status{State: "original", ETag: assetETag(a)}, nil
	}
	return Status{State: "preparing"}, nil
}

// Serve sends the episode's audio: the rendition for the user's settings
// when it is ready, the unprocessed download while it renders, and 202 while
// nothing is on disk yet. The caller has checked the user may hear it.
//
// A client that applies effects itself (DeviceEffects) gets the original,
// and a download of it as soon as the server's copy is complete, or from
// the growing copy while it arrives (downloadGrowing).
//
// Each response is logged once it ends ("audio response", audiolog).
func (m *Manager) Serve(w http.ResponseWriter, r *http.Request, userID, episodeID int64) {
	lw := audiolog.Wrap(w)
	start := time.Now()
	defer func() {
		audiolog.Log(m.Log, lw, r, audiolog.Entry{Episode: episodeID, User: userID, Start: start})
	}()
	m.serve(lw, r, userID, episodeID)
}

func (m *Manager) serve(w http.ResponseWriter, r *http.Request, userID, episodeID int64) {
	onDevice := DeviceEffects(r)
	// ?v=original asks for the original by name: never a rendition, and it
	// starts no render (native app request 36).
	original := r.URL.Query().Get("v") == "original"
	st, err := m.InfoFor(userID, episodeID, onDevice || original)
	if err != nil {
		http.Error(w, "audio is not available", http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	download := r.URL.Query().Get("download") == "1"
	if download && (onDevice || original) && st.State == "preparing" {
		m.downloadGrowing(w, r, episodeID)
		return
	}
	switch st.State {
	case "failed":
		if download {
			http.Error(w, "audio is not available", http.StatusNotFound)
			return
		}
		m.stream(w, r, episodeID) // the publisher may still serve it; the client says so if not
	case "ready":
		w.Header().Set("Content-Type", st.Rendition.ContentType)
		wire.Set(w.Header(), wire.Audio, "rendition "+st.Rendition.Key)
		w.Header().Set("ETag", st.ETag) // strong: If-Range resumes only the same file
		http.ServeFile(w, r, st.Rendition.Path)
	case "original":
		a, _ := m.Store.Asset(episodeID)
		if a.ContentType != "" {
			w.Header().Set("Content-Type", a.ContentType)
		}
		wire.Set(w.Header(), wire.Audio, "original")
		w.Header().Set("ETag", st.ETag)
		http.ServeFile(w, r, a.Path)
	default:
		if !download {
			// Play at once: pass the publisher's file through while the server prepares its copy.
			m.stream(w, r, episodeID)
			return
		}
		// A download must never save a growing or foreign file: come back later.
		w.Header().Set("Retry-After", "3")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, `{"state":"preparing"}`)
	}
}

// downloadGrowing answers a download of the original while the server has
// no finished copy: it joins (or starts) the fetch and, once the publisher's
// headers are in, sends the growing copy when it may (fill.streamable): the
// same bytes and ETag as the finished file, so the client keeps one timeline
// and can resume with If-Range. Otherwise 202: come back shortly.
func (m *Manager) downloadGrowing(w http.ResponseWriter, r *http.Request, episodeID int64) {
	f, err := m.fillFor(episodeID)
	if err != nil {
		http.Error(w, "audio is not available", http.StatusNotFound)
		return
	}
	if _, _, done, ferr, _ := f.state(); done && ferr != nil {
		http.Error(w, "the publisher's audio is not available", http.StatusBadGateway)
		return
	}
	{
		if _, _, done, _, _ := f.state(); done {
			a, _ := m.Store.Asset(episodeID)
			if a.Path != "" {
				w.Header().Set("Content-Type", a.ContentType)
				wire.Set(w.Header(), wire.Audio, "original")
				w.Header().Set("ETag", assetETag(a))
				http.ServeFile(w, r, a.Path)
				return
			}
		}
		if f.streamable() {
			m.serveFill(w, r, f, "original")
			return
		}
	}
	// A download must never save a growing or foreign file it cannot check:
	// come back when the copy is complete.
	w.Header().Set("Retry-After", "3")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	io.WriteString(w, `{"state":"preparing"}`)
}

func (m *Manager) path(parts ...string) string {
	return filepath.Join(append([]string{m.Dir}, parts...)...)
}

func (m *Manager) runAudio(ctx context.Context, payload json.RawMessage) error {
	var j audioJob
	if err := json.Unmarshal(payload, &j); err != nil {
		return jobs.Permanent(err)
	}
	if err := j.Settings.Validate(); err != nil {
		return jobs.Permanent(err)
	}
	if j.Settings.Unprocessed() {
		return nil // queued before; the original needs no render
	}
	ducks := m.ducks(j.Episode, j.Settings)
	k := j.Settings.CleanKey() + "-" + j.Settings.EditKeyWith(nil, ducks)
	if _, err := m.Store.Rendition(j.Episode, k); err == nil {
		return nil
	}
	log := m.Log.With("episode", j.Episode)
	if m.obsolete(j, k) {
		log.Info("render skipped: no one wants these settings any more", "key", k, "user", j.User)
		return nil
	}
	asset, err := m.Store.Asset(j.Episode)
	if _, statErr := os.Stat(asset.Path); err != nil || statErr != nil {
		if err := m.checkStorage(j.User); err != nil {
			return err
		}
		if asset, err = m.download(ctx, j.Episode); err != nil {
			return err
		}
		m.ready(j.User, j.Episode, "original", "") // the original can be played while the render runs
	}
	oa, err := m.originalAnalysis(ctx, j.Episode, asset)
	if err != nil {
		return fmt.Errorf("analysis: %w", err)
	}
	out := m.path("renditions", strconv.FormatInt(j.Episode, 10)+"-"+k+j.Settings.Ext())
	er, err := m.Renderer.Render(ctx, asset.Path, out, j.Settings, nil, oa, ducks...)
	if err != nil {
		return err // "render: …"
	}
	settings, _ := json.Marshal(j.Settings)
	loud, _ := json.Marshal(er.Loudness)
	r := store.Rendition{EpisodeID: j.Episode, Key: k, Path: out, Bytes: er.Bytes, ContentType: j.Settings.ContentType(),
		Duration: er.Duration, Settings: settings, Loudness: loud}
	if len(er.Timeline) != 1 || er.Trimmed > 0 {
		r.Timeline, _ = json.Marshal(er.Timeline)
	}
	if err := m.Store.PutRendition(r); err != nil {
		os.Remove(out) // nothing would ever find or prune it
		return err
	}
	log.Info("audio rendered", "seconds", int(er.SourceDuration), "bytes", er.Bytes, "render_s", int(er.Wall),
		"predicted_lufs", er.Predicted, "measured_lufs", er.Loudness.I, "passes", er.Passes)
	m.ready(j.User, j.Episode, "ready", k)
	m.Prune()
	return nil
}

// obsolete reports whether nobody wants the rendition k an audio job would
// make any more: the user who asked now resolves to other settings (or to
// no processing: the original), and nobody else who has the episode queued
// or prepared resolves to k. Settings changes queue a new job per change, so
// this drops the ones a later change replaced. A job for nobody in
// particular is always kept, and so is one when a lookup fails.
//
// Someone who played the episode without queueing it and whose request was
// merged into this job (same key) is not seen here; their player asks for
// the status again while it waits, which queues the render anew.
func (m *Manager) obsolete(j audioJob, k string) bool {
	if j.User == 0 || m.wantsKey(j.User, j.Episode, k) {
		return false
	}
	for _, u := range m.Store.WantingRender(j.Episode) {
		if u != j.User && m.wantsKey(u, j.Episode, k) {
			return false
		}
	}
	return true
}

// wantsKey reports whether a user's current settings for an episode make
// the rendition k (true when they cannot be read).
func (m *Manager) wantsKey(user, episode int64, k string) bool {
	s, err := m.Settings(user, episode)
	if err != nil {
		return true
	}
	return !s.Unprocessed() && m.key(episode, s) == k
}

// errKind describes a network error without its URL.
func errKind(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	msg := err.Error()
	if strings.Contains(msg, "://") {
		return "network error"
	}
	return msg
}

// Prune keeps the disk under the server-wide cap by removing audio nobody
// has queued, least recently used first. It returns the bytes freed.
func (m *Manager) Prune() int64 {
	l, err := m.Store.Limits()
	if err != nil || l.StorageBytes <= 0 {
		return 0
	}
	return m.PruneTo(l.StorageBytes)
}

// PruneTo removes unqueued audio until at most target bytes remain.
func (m *Manager) PruneTo(target int64) int64 {
	used, err := m.Store.AudioBytes()
	if err != nil || used <= target {
		return 0
	}
	cands, err := m.Store.PruneCandidates(500)
	if err != nil {
		return 0
	}
	var freed int64
	for _, c := range cands {
		if used-freed <= target {
			break
		}
		if err := m.Store.ForgetAudio(c.EpisodeID); err != nil {
			continue
		}
		for _, p := range c.Paths {
			if strings.HasPrefix(p, m.Dir) {
				os.Remove(p)
			}
		}
		freed += c.Bytes
	}
	if freed > 0 {
		m.Log.Info("audio pruned", "freed_bytes", freed)
	}
	return freed
}

// Init creates the directories and clears leftovers of interrupted work.
func (m *Manager) Init() error {
	for _, d := range []string{"assets", "renditions", "tmp", "art"} {
		if err := os.MkdirAll(m.path(d), 0o750); err != nil {
			return err
		}
	}
	old, _ := filepath.Glob(m.path("tmp", "*"))
	for _, p := range old {
		os.RemoveAll(p)
	}
	parts, _ := filepath.Glob(m.path("*", "*.part"))
	for _, p := range parts {
		os.Remove(p)
	}
	return nil
}

func (m *Manager) runPalette(ctx context.Context, payload json.RawMessage) error {
	var j paletteJob
	if err := json.Unmarshal(payload, &j); err != nil {
		return jobs.Permanent(err)
	}
	var imageURL string
	if j.Episode != 0 {
		ep, show, err := m.Store.EpisodeArt(j.Episode)
		if err != nil {
			return jobs.Permanent(err)
		}
		if ep == "" || ep == show {
			return nil // the show's palette applies
		}
		imageURL = ep
	} else {
		shows, err := m.Store.ShowImage(j.Show)
		if err != nil {
			return jobs.Permanent(err)
		}
		imageURL = shows
	}
	if imageURL == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return jobs.Permanent(errors.New("bad artwork address"))
	}
	req.Header.Set("User-Agent", ua.String())
	res, err := m.Client.Do(req)
	if err != nil {
		return fmt.Errorf("artwork fetch failed: %s", errKind(err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		err := fmt.Errorf("artwork: status %d", res.StatusCode)
		if res.StatusCode/100 == 4 {
			return jobs.Permanent(err)
		}
		return err
	}
	p, err := palette.Decode(res.Body)
	if err != nil {
		p = palette.Neutral() // unreadable artwork still gets a usable player
	}
	b, _ := json.Marshal(p)
	if j.Episode != 0 {
		return m.Store.SetEpisodePalette(j.Episode, string(b))
	}
	return m.Store.SetShowPalette(j.Show, imageURL, string(b))
}

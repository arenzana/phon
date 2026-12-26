// SPDX-License-Identifier: AGPL-3.0-or-later

// Package ai runs the AI roles on an episode once Phon has its audio:
// transcription (only when the feed has no timed transcript), sponsor reads
// and chapters (only when the publisher gave none).
//
// The configuration is the one measured in the AI evaluation (eval/RESULTS.md
// on the ai-eval branch): Parakeet on the server's own CPU through the
// OpenAI-compatible provider, sponsors with Claude Haiku 5.5 at medium effort
// as a direct request, chapters with Claude Sonnet 5.5 at low effort through
// the Message Batches API (half price), polled. The models themselves come
// from the fixed stack (store.AIStack), never from here.
//
// Spend is charged to the server (user 0) and checked against the configured
// monthly limit (limits.ai_month_micros). Near the limit sponsors go first:
// chapters stop while less than a tenth of the limit is left, so the cheap,
// useful-while-listening role keeps running. Work paused by the limit waits
// and is queued again when there is room (a new month, or a higher limit).
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"phon/internal/jobs"
	"phon/internal/store"
)

// Job kinds.
const (
	JobTranscribe = "ai.transcribe"
	JobSponsors   = "ai.sponsors"
	JobChapters   = "ai.chapters"
)

// Roles of the fixed AI stack.
const (
	RoleTranscribe = "transcribe"
	RoleSponsors   = "sponsors"
	RoleChapters   = "chapters"
)

// Estimated reply sizes (thinking included) for the spend check.
const (
	estOutSponsors = 3000
	estOutChapters = 4000
)

// Manager runs the AI jobs.
type Manager struct {
	Store  *store.Store
	Jobs   *jobs.Runner
	FFmpeg string
	Log    *slog.Logger
	// HTTP talks to the speech workers (Voz, Parakeet). They are set by
	// the admin (PHON_VOZ_URL, PHON_PARAKEET_URL) and live on the compose
	// network or a private one (Tailscale), so it is not the public-only
	// fetch client.
	HTTP *http.Client
	// Workers probes the speech workers (nil: made by Register).
	Workers     *Workers
	workersOnce sync.Once
	// Changed tells users their data changed (new chapters or transcript).
	Changed func(users ...int64)
	// EdgeOffer tells a user's devices about a job they could take (a
	// silent push). Devices also list open offers themselves.
	EdgeOffer func(userID, jobID int64)
}

type job struct {
	Episode  int64 `json:"episode"`
	Priority int   `json:"priority,omitempty"`
	// Force transcribes here even when a transcript exists or devices
	// could do it (a device's result failed its spot check).
	Force bool `json:"force,omitempty"`
}

// Register installs the job handlers: one of each at a time.
func (m *Manager) Register() {
	if m.HTTP == nil {
		// A worker on another machine that does not answer is found out in
		// seconds (dial) or a couple of minutes (TCP keep-alive), not at the
		// end of the 90-minute limit.
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}).DialContext
		m.HTTP = &http.Client{Timeout: 90 * time.Minute, Transport: tr}
	}
	m.workers()
	m.Jobs.Handle(JobTranscribe, 1, 90*time.Minute, m.runTranscribe)
	m.Jobs.Handle(JobSponsors, 1, 15*time.Minute, m.runSponsors)
	m.Jobs.Handle(JobChapters, 1, 15*time.Minute, m.runChapters) // direct calls (batch off) take a minute or two
	m.Jobs.Handle(JobEdgeCheck, 1, 15*time.Minute, m.runEdgeCheck)
	m.Jobs.Handle(JobSpeakers, 1, 30*time.Minute, m.runSpeakers)
	m.Jobs.Handle(JobVoices, 1, 15*time.Minute, m.runVoices)
}

// Priorities. A played episode outranks a queued one, which outranks a new one.
// Played episodes (and shows prepared in full) are not left to devices.
const (
	PrioPlay   = 90
	PrioQueued = 80
	PrioNew    = 60
)

// There is no backfill: AI runs for new episodes as their audio arrives, and
// for older ones only when someone queues or plays them.

// Queue starts the AI work for an episode whose audio Phon now has, if
// someone wants it: queued, started or played, or prepared in full ahead
// of time for someone who plays nearly every episode of the show (while
// the budget allows prefetching). Otherwise it waits until someone queues
// or plays the episode (QueueAt).
func (m *Manager) Queue(episodeID int64) {
	wanted, err := m.Store.AIWanted(episodeID, m.PrefetchAI())
	if err != nil {
		return
	}
	if !wanted {
		if v, _ := m.Store.GetKV(wantPrefix + strconv.FormatInt(episodeID, 10)); v == "" {
			return
		}
	}
	m.QueueAt(episodeID, PrioNew)
}

// wantPrefix marks an episode someone asked for before Phon had its audio.
const wantPrefix = "ai:want:"

// QueueAt starts the AI work for an episode someone asked for (queued or
// played), at a priority; a job already queued is raised, never lowered.
// Cheap to call often (clients poll the audio status): an episode already
// through the AI roles is left alone, and one without audio yet is marked
// so it starts when the audio arrives.
func (m *Manager) QueueAt(episodeID int64, prio int) {
	if v, _ := m.Store.GetKV(doneKey(RoleSponsors, episodeID)); v != "" {
		return
	}
	if _, err := m.Store.ResolveAI(0, RoleSponsors); err != nil {
		return // nothing configured
	}
	if _, err := m.Store.Asset(episodeID); err != nil {
		m.Store.SetKV(wantPrefix+strconv.FormatInt(episodeID, 10), "1")
		return
	}
	// Polled every few seconds: a transcription that failed in the last day,
	// or ran in the last few hours without getting through every role (no
	// AI coverage, say), is not queued again on each poll.
	now := time.Now()
	// Being played while the transcription is still on offer to a device: run
	// the job again now, so it takes the work back (edgeFirst) instead of
	// waiting out the offer. The hand-off counts as a finished run, so the
	// guard below would otherwise keep it waiting up to the deadline.
	offered := false
	if prio >= PrioPlay {
		if ej, err := m.Store.LatestEdgeJob(episodeID, EdgeKind); err == nil && ej.Status == "open" {
			offered = true
			// Nothing to take back while this server's speech workers are
			// offline (as last seen): the offer stays with the devices.
			if m.serverSTTOfflineSeen() {
				return
			}
		}
	}
	if !offered && m.Store.RecentlyFinished(fmt.Sprintf("%s:%d", JobTranscribe, episodeID), now.Add(-24*time.Hour), now.Add(-6*time.Hour)) {
		return
	}
	m.enqueue(JobTranscribe, episodeID, prio)
}

func (m *Manager) enqueue(kind string, episodeID int64, prio int) {
	m.enqueueAfter(kind, episodeID, prio, 0)
}

func (m *Manager) enqueueAfter(kind string, episodeID int64, prio int, after time.Duration) {
	var at time.Time
	if after > 0 {
		at = time.Now().Add(after)
	}
	err := m.Jobs.Enqueue(kind, job{Episode: episodeID, Priority: prio}, store.JobOptions{
		Dedupe: fmt.Sprintf("%s:%d", kind, episodeID), Priority: prio, MaxAttempts: 4, RunAfter: at})
	if err != nil {
		m.Log.Error("ai: queue", "kind", kind, "episode", episodeID, "err", err)
	}
}

func (m *Manager) changed(episodeID int64) {
	if m.Changed == nil {
		return
	}
	if users, err := m.Store.EpisodeListeners(episodeID); err == nil && len(users) > 0 {
		m.Changed(users...)
	}
}

func decode(payload json.RawMessage) (job, error) {
	var j job
	if err := json.Unmarshal(payload, &j); err != nil {
		return j, jobs.Permanent(err)
	}
	if j.Priority == 0 {
		j.Priority = PrioNew
	}
	return j, nil
}

// ---------------------------------------------------------------- transcribe

// errFeedTranscriptPending: the feed names a transcript the details job has
// not fetched yet. Retried: if it turns up, no transcription is needed.
var errFeedTranscriptPending = errors.New("ai: waiting for the publisher's transcript")

func (m *Manager) runTranscribe(ctx context.Context, payload json.RawMessage) error {
	j, err := decode(payload)
	if err != nil {
		return err
	}
	log := m.Log.With("episode", j.Episode)
	if t, err := m.Store.Transcript(j.Episode, ""); err == nil && t.Timed && !j.Force {
		// Never labelled (ours from before speaker labels existed, or the
		// publisher's): label it first; chapters wait for it.
		// The publisher's (timed) is labelled by Who too.
		if m.Store.NoSpeakersReason(j.Episode) == "" && !segmentsHaveSpeakers(t.Segments) && !segmentsPublisherNamed(t.Segments) {
			m.speakersJob(j.Episode)
		}
		m.textJobs(j) // the feed's (or ours, from before): straight to the text roles
		return nil
	}
	if m.feedTranscriptPending(j.Episode) {
		return errFeedTranscriptPending
	}
	asset, err := m.Store.Asset(j.Episode)
	if err != nil {
		return nil // no copy yet: queued again when there is one
	}
	edgeLang := ""
	if actx, err := m.Store.AIContextFor(j.Episode); err == nil {
		edgeLang = language(actx.Language)
	}
	if m.edgeFirst(j, asset, edgeLang) {
		return nil // a device does it, or has
	}
	c, err := m.Store.AIAllowed(0, RoleTranscribe)
	free := err == nil && sttMicrosPerSecond(c.BaseURL, c.Model) == 0
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil // no transcription configured
	case errors.Is(err, store.ErrAIPaused):
		if c2, err2 := m.Store.ResolveAI(0, RoleTranscribe); err2 == nil && sttMicrosPerSecond(c2.BaseURL, c2.Model) == 0 {
			c, free, err = c2, true, nil // a local model costs nothing: the limit does not apply
		} else {
			m.wait(RoleTranscribe, j, "", 0)
			return nil
		}
	case err != nil:
		return err
	}
	actx, err := m.Store.AIContextFor(j.Episode)
	if err != nil {
		return jobs.Permanent(err)
	}
	start := time.Now()
	device, why := m.Store.AIDeviceFor(j.Episode)
	x := sttExtra{Vocab: Terms(actx), Device: device}
	// The feed's language is a hint: Voz's Ear says what is spoken.
	out, used, err := m.transcribeWithFallback(ctx, log, c, language(actx.Language), asset.Path, x, why, j.Episode)
	var el errLanguage
	if errors.As(err, &el) {
		m.Store.SetSpokenLanguage(j.Episode, el.Lang)
		return jobs.Permanent(fmt.Errorf("%w (the episode is in %s)", err, el.Lang))
	}
	if err != nil {
		return err
	}
	c.Model, c.BaseURL = used.Model, used.BaseURL
	segs, dur := out.Segs, out.Duration
	lang := actx.Language
	if out.Language != "" {
		lang = out.Language
		m.Store.SetSpokenLanguage(j.Episode, lang)
	}
	if dur == 0 {
		dur = asset.Duration
	}
	if ej, err := m.Store.LatestEdgeJob(j.Episode, EdgeKind); err == nil && ej.Status == "done" && !j.Force {
		log.Info("ai: a device's transcript came in meanwhile, keeping it")
		return nil
	}
	b, _ := json.Marshal(segs)
	if err := m.Store.PutTranscript(j.Episode, store.TranscriptSTT, c.Model, lang, b); err != nil {
		return err
	}
	cost := int64(0)
	if !free {
		cost = int64(dur) * sttMicrosPerSecond(c.BaseURL, c.Model)
	}
	m.Store.RecordAIUsage(0, c.Provider, RoleTranscribe, c.UserKey, int64(dur), cost)
	took := time.Since(start)
	log.Info("ai: transcribed", "model", c.Model, "audio_s", int(dur), "took", took.Round(time.Second),
		"x_realtime", fmt.Sprintf("%.1f", dur/max(took.Seconds(), 1)), "segments", len(segs), "cost_micros", cost)
	m.changed(j.Episode)
	m.speakersJob(j.Episode) // before textJobs: chapters wait for speaker labels
	m.textJobs(j)
	return nil
}

// transcribeWithFallback runs the transcription on the configured engine,
// or on the fallback (Parakeet) when that fails or is offline. When no
// worker can be reached the job waits for one (jobs.Later) without using
// an attempt; other failures are returned as they are (retried, counted).
func (m *Manager) transcribeWithFallback(ctx context.Context, log *slog.Logger, c store.AIChoice, lang, path string, x sttExtra, why string, ep int64) (sttOut, STTChoice, error) {
	w := m.workers()
	used := STTChoice{BaseURL: c.BaseURL, Model: c.Model}
	fb, hasFB := m.STTFallback()
	hasFB = hasFB && !(fb.BaseURL == c.BaseURL && fb.Model == c.Model)
	primary, fbName := workerFor(c.BaseURL), ""
	if hasFB {
		fbName = workerFor(fb.BaseURL)
	}
	up := func(name string) bool { return name == "" || w.Status(ctx, name).Up() }
	waitErr := func(cause error) error {
		names := []string{primary}
		if hasFB {
			names = append(names, fbName)
		}
		d := m.offlineWait(ctx, names...)
		log.Info("ai: transcription waits for a speech worker", "retry_in", d, "err", cause)
		return jobs.Later(fmt.Errorf("%w: %v", errWorkersOffline, cause), d)
	}
	run := func(ch STTChoice, name string) (sttOut, error) {
		done := w.Sending(ch.BaseURL)
		out, err := transcribeFile(ctx, m.HTTP, m.FFmpeg, ch.BaseURL, c.Key, ch.Model, lang, path, x)
		done()
		if name == WorkerVoz {
			m.Store.RecordVozCall(ep, "transcribe", ch.Model, x.Device, why)
		}
		if isUnreachable(err) && name != "" {
			w.MarkOffline(name, err)
		}
		return out, err
	}

	var err error
	if up(primary) {
		var out sttOut
		out, err = run(used, primary)
		var el errLanguage
		if err == nil || errors.As(err, &el) {
			return out, used, err
		}
		if !hasFB {
			if isUnreachable(err) {
				return sttOut{}, used, waitErr(err)
			}
			return sttOut{}, used, err
		}
		log.Warn("ai: transcription failed, trying the fallback", "model", c.Model, "fallback", fb.Model, "device", x.Device != "", "err", err)
	} else {
		if !hasFB {
			return sttOut{}, used, waitErr(fmt.Errorf("%s is offline", primary))
		}
		err = errUnreachable{err: fmt.Errorf("%s is offline", primary)}
		log.Info("ai: speech worker offline, using the fallback", "worker", primary, "fallback", fb.Model)
	}
	if !up(fbName) {
		if isUnreachable(err) {
			return sttOut{}, used, waitErr(err)
		}
		return sttOut{}, used, err // the engine failed on this episode; the fallback is down too
	}
	out, ferr := run(fb, fbName)
	if ferr == nil {
		return out, fb, nil
	}
	if isUnreachable(ferr) {
		if isUnreachable(err) {
			return sttOut{}, used, waitErr(ferr)
		}
		return sttOut{}, used, err
	}
	return sttOut{}, used, ferr
}

// STTChoice is a speech-to-text endpoint and model.
type STTChoice struct {
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
}

// STTFallback is the engine to try when Voz fails: Parakeet in the compose
// stack (store.ParakeetURL; "" turns it off).
func (m *Manager) STTFallback() (STTChoice, bool) {
	if store.ParakeetURL == "" {
		return STTChoice{}, false
	}
	return STTChoice{BaseURL: store.ParakeetURL, Model: "parakeet"}, true
}

// QueueFor is QueueAt for an episode a user just queued or played: the
// transcription serves the device that did it (why: store.DevicePlayed or
// DeviceQueued), or the user's primary device when the request named none.
func (m *Manager) QueueFor(userID, episodeID int64, prio int, device, why string) {
	m.Store.NoteAIDevice(episodeID, userID, device, why)
	m.QueueAt(episodeID, prio)
}

// textJobs queues sponsors first, then chapters just below it.
func (m *Manager) textJobs(j job) {
	m.enqueue(JobSponsors, j.Episode, j.Priority)
	m.enqueue(JobChapters, j.Episode, j.Priority-1)
}

// language is the ISO 639-1 part of a feed's language ("en-us" → "en").
func language(l string) string {
	l = strings.ToLower(strings.TrimSpace(l))
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i]
	}
	if len(l) != 2 {
		return ""
	}
	return l
}

// feedTranscriptPending reports whether the feed names a transcript whose
// details job is still to run.
func (m *Manager) feedTranscriptPending(episodeID int64) bool {
	d, err := m.Store.EpisodeDetailSource(episodeID)
	if err != nil {
		return false
	}
	var it struct {
		Transcripts []json.RawMessage `json:"transcripts"`
	}
	if json.Unmarshal(d.Meta, &it) != nil || len(it.Transcripts) == 0 {
		return false
	}
	v, _ := m.Store.GetKV("details:transcript:" + strconv.FormatInt(episodeID, 10))
	parts := strings.Split(v, ":")
	return v == "" || (len(parts) == 3 && parts[1] == "queued")
}

// ---------------------------------------------------------------- text roles

// textInput is the transcript as the models see it, with the feed's terms.
type textInput struct {
	units      []Unit
	transcript string
	terms      string
	stamp      string // identifies the transcript the result was made from
	fixes      bool   // ask the chapters call for name fixes (our own transcript, feed terms known)
}

func (m *Manager) textInput(episodeID int64) (textInput, bool, error) {
	t, err := m.Store.Transcript(episodeID, "")
	if errors.Is(err, store.ErrNotFound) || (err == nil && !t.Timed) {
		return textInput{}, false, nil
	}
	if err != nil {
		return textInput{}, false, err
	}
	segs, err := ParseSegments(t.Segments)
	if err != nil {
		return textInput{}, false, jobs.Permanent(err)
	}
	us := MakeUnits(segs)
	if len(us) == 0 {
		return textInput{}, false, nil
	}
	in := textInput{units: us, transcript: RenderUnits(us), stamp: t.Source + ":" + strconv.FormatInt(t.CreatedAt, 10)}
	if c, err := m.Store.AIContextFor(episodeID); err == nil {
		in.terms = termsBlock(Terms(c))
	}
	in.fixes = in.terms != "" && t.Source == store.TranscriptSTT
	return in, true, nil
}

func doneKey(role string, episodeID int64) string {
	return "ai:done:" + role + ":" + strconv.FormatInt(episodeID, 10)
}

func (m *Manager) runSponsors(ctx context.Context, payload json.RawMessage) error {
	j, err := decode(payload)
	if err != nil {
		return err
	}
	// The server's key pays only for shows a covered user follows.
	if !m.Store.EpisodeCovered(j.Episode) {
		return nil
	}
	in, ok, err := m.textInput(j.Episode)
	if err != nil || !ok {
		return err
	}
	if v, _ := m.Store.GetKV(doneKey(RoleSponsors, j.Episode)); v == in.stamp {
		return nil
	}
	c, err := m.Store.ResolveAI(0, RoleSponsors)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if c.Provider != "anthropic" {
		return jobs.Permanent(fmt.Errorf("ai: sponsors: provider %s is not supported yet", c.Provider))
	}
	task := in.terms + sponsorsTask
	if est := estimateMicros(c.Model, in.transcript+task, m.estOut(RoleSponsors, estOutSponsors), false); !m.allowed(RoleSponsors, c, est) {
		m.wait(RoleSponsors, j, c.Provider, est)
		return nil
	}
	start := time.Now()
	r, err := complete(ctx, anthropicClient(c.Key, c.BaseURL), c.Model, RoleSponsors, in.transcript, task)
	cost := costMicros(c.Model, r.In, r.Out, false)
	if r.In > 0 {
		m.Store.RecordAIUsage(0, c.Provider, RoleSponsors, c.UserKey, r.In+r.Out, cost)
		m.noteOutput(RoleSponsors, r.Out)
	}
	if err != nil {
		return err
	}
	spans, err := ParseSponsors(r.Text, in.units)
	if err != nil {
		return err
	}
	if err := m.saveSponsors(j.Episode, spans, in.stamp, 0); err != nil {
		return err
	}
	m.Log.Info("ai: sponsors", "episode", j.Episode, "model", c.Model, "spans", len(spans), "took", time.Since(start).Round(time.Second),
		"in", r.In, "out", r.Out, "cost_micros", cost)
	m.changed(j.Episode)
	return nil
}

// saveSponsors stores sponsor spans: shared (owner 0) or one user's own.
func (m *Manager) saveSponsors(ep int64, spans []Span, stamp string, owner int64) error {
	chs := make([]store.NewChapter, 0, len(spans))
	for _, s := range spans {
		title := "Sponsor"
		if strings.Contains(s.Brand, ", ") {
			title = "Sponsors: " + s.Brand
		} else if s.Brand != "" {
			title = "Sponsor: " + s.Brand
		}
		chs = append(chs, store.NewChapter{Kind: "sponsor", Title: title, Start: s.Start, End: s.End, Confidence: 0.9})
	}
	if owner != 0 {
		if err := m.Store.ReplaceUserChapters(owner, ep, store.ChapterSourceSponsor, chs); err != nil {
			return err
		}
		m.Store.SetKV(userDoneKey(RoleSponsors, ep, owner), stamp)
		return nil
	}
	if err := m.Store.ReplaceChapters(ep, store.ChapterSourceSponsor, chs); err != nil {
		return err
	}
	m.Store.SetKV(doneKey(RoleSponsors, ep), stamp)
	return nil
}

// userDoneKey marks a user's own result (their own key) for a transcript.
func userDoneKey(role string, episodeID, userID int64) string {
	return doneKey(role, episodeID) + ":u" + strconv.FormatInt(userID, 10)
}

// pending batch, kept in kv under ai:batch:<episode> until its result is in.
type pending struct {
	Batch    string    `json:"batch"`
	Model    string    `json:"model"`
	Provider string    `json:"provider"`
	UserKey  bool      `json:"user_key,omitempty"`
	Est      int64     `json:"est_micros"`
	Starts   []float64 `json:"starts"` // unit start times, to map the reply's unit ids
	Stamp    string    `json:"stamp"`
	At       int64     `json:"at"` // submitted, unix ms
	// Speakers are the speaker ids the call was asked to name; NamesOnly
	// when the episode has the publisher's chapters and only names were asked.
	Speakers  []string `json:"speakers,omitempty"`
	NamesOnly bool     `json:"names_only,omitempty"`
	// Owner is the user whose own key made the result and who alone sees
	// it (an untrusted device result); 0 = shared.
	Owner int64 `json:"owner,omitempty"`
}

const batchPrefix = "ai:batch:"

func (m *Manager) runChapters(ctx context.Context, payload json.RawMessage) error {
	j, err := decode(payload)
	if err != nil {
		return err
	}
	// Speaker labels come first: this call names the speakers. The
	// speakers job queues this one again when it ends.
	if m.Store.OpenJob(JobSpeakers, j.Episode) {
		return nil
	}
	// The server's key pays only for shows a covered user follows.
	if !m.Store.EpisodeCovered(j.Episode) {
		return nil
	}
	in, task, p, ok, err := m.chaptersInput(j.Episode)
	if err != nil || !ok {
		return err
	}
	if v, _ := m.Store.GetKV(doneKey(p.doneRole(), j.Episode)); v == in.stamp {
		return nil
	}
	key := batchPrefix + strconv.FormatInt(j.Episode, 10)
	if v, _ := m.Store.GetKV(key); v != "" {
		return nil // already submitted: the poller collects it
	}
	c, err := m.Store.ResolveAI(0, RoleChapters)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if c.Provider != "anthropic" {
		return jobs.Permanent(fmt.Errorf("ai: chapters: provider %s is not supported yet", c.Provider))
	}
	batch := m.Batch()
	est := estimateMicros(c.Model, in.transcript+task, m.estOut(RoleChapters, estOutChapters), batch)
	if !m.allowed(RoleChapters, c, est) {
		m.wait(RoleChapters, j, c.Provider, est)
		return nil
	}
	if !batch {
		start := time.Now()
		r, err := complete(ctx, anthropicClient(c.Key, c.BaseURL), c.Model, RoleChapters, in.transcript, task)
		if r.In > 0 {
			m.Store.RecordAIUsage(0, c.Provider, RoleChapters, c.UserKey, r.In+r.Out, costMicros(c.Model, r.In, r.Out, false))
			m.noteOutput(RoleChapters, r.Out)
		}
		if err != nil {
			return err
		}
		n, names, err := m.saveReply(j.Episode, r.Text, p)
		if err != nil {
			return jobs.Permanent(err)
		}
		m.Log.Info("ai: chapters", "episode", j.Episode, "model", c.Model, "chapters", n, "names", names, "took", time.Since(start).Round(time.Second),
			"in", r.In, "out", r.Out, "cost_micros", costMicros(c.Model, r.In, r.Out, false))
		return nil
	}
	id, err := submitBatch(ctx, anthropicClient(c.Key, c.BaseURL), "episode-"+strconv.FormatInt(j.Episode, 10), c.Model, RoleChapters, in.transcript, task)
	if err != nil {
		return err
	}
	p.Batch, p.Model, p.Provider, p.UserKey, p.Est, p.At = id, c.Model, c.Provider, c.UserKey, est, time.Now().UnixMilli()
	b, _ := json.Marshal(p)
	if err := m.Store.SetKV(key, string(b)); err != nil {
		return err
	}
	m.Log.Info("ai: chapters batch submitted", "episode", j.Episode, "model", c.Model, "units", len(in.units), "est_micros", est)
	return nil
}

// chaptersInput builds the chapters call for an episode: the transcript
// (with speaker ids when names are wanted), the task, and what is needed to
// read the reply. ok is false when there is nothing to ask: no timed
// transcript, or the publisher's chapters exist and every speaker is named.
// The server's job and devices with their own key use the same input.
func (m *Manager) chaptersInput(ep int64) (textInput, string, pending, bool, error) {
	// The publisher's chapters (feed file, ID3, show-note timestamps) win:
	// then only the speaker names are asked for, if any are missing.
	has, err := m.Store.HasChapters(ep, "feed", "id3", "notes")
	if err != nil {
		return textInput{}, "", pending{}, false, err
	}
	in, ok, err := m.textInput(ep)
	if err != nil || !ok {
		return in, "", pending{}, false, err
	}
	var speakers []string
	if strings.HasPrefix(in.stamp, store.TranscriptSTT+":") && HasSpeakers(in.units) {
		named := m.Store.TranscriptSpeakerNames(ep, store.TranscriptSTT)
		for id := range unitSpeakers(in.units) {
			if named[id].Name == "" {
				speakers = append(speakers, id)
			}
		}
		sort.Strings(speakers)
	}
	// Chapters already made from this very transcript (it was labelled
	// afterwards: phon ai diarize --missing): keep them, ask for the names.
	if !has && len(speakers) > 0 {
		if v, _ := m.Store.GetKV(doneKey(RoleChapters, ep)); v == in.stamp {
			has = true
		}
	}
	if has && len(speakers) == 0 {
		return in, "", pending{}, false, nil
	}
	task := in.terms + chaptersTask
	if in.fixes {
		task += fixesTask
	}
	var people []string
	if len(speakers) > 0 {
		if actx, err := m.Store.AIContextFor(ep); err == nil {
			people = actx.People
		}
		in.transcript = RenderUnitsSpeakers(in.units)
		task += speakersTask(people, false)
	}
	if has {
		task = in.terms + speakersTask(people, true)
	}
	p := pending{Stamp: in.stamp, Speakers: speakers, NamesOnly: has}
	for _, u := range in.units {
		p.Starts = append(p.Starts, u.Start)
	}
	return in, task, p, true, nil
}

// doneRole is the done-key role of a chapters call.
func (p pending) doneRole() string {
	if p.NamesOnly {
		return "names"
	}
	return RoleChapters
}

// Poll collects finished chapter batches and queues work the spend limit
// paused once there is room again. Call it every minute or two.
func (m *Manager) Poll(ctx context.Context) {
	ps, err := m.Store.KVWithPrefix(batchPrefix)
	if err != nil {
		m.Log.Error("ai: list batches", "err", err)
		return
	}
	for k, v := range ps {
		ep, _ := strconv.ParseInt(strings.TrimPrefix(k, batchPrefix), 10, 64)
		var p pending
		if json.Unmarshal([]byte(v), &p) != nil {
			m.Store.DeleteKV(k)
			continue
		}
		m.collect(ctx, ep, k, p)
	}
	m.resume()
}

func (m *Manager) collect(ctx context.Context, ep int64, key string, p pending) {
	c, err := m.Store.ResolveAI(0, RoleChapters)
	if err != nil {
		return
	}
	r, err := batchResult(ctx, anthropicClient(c.Key, c.BaseURL), p.Batch)
	if errors.Is(err, errPending) {
		return
	}
	log := m.Log.With("episode", ep, "batch", p.Batch)
	if r.In > 0 {
		m.Store.RecordAIUsage(0, p.Provider, RoleChapters, p.UserKey, r.In+r.Out, costMicros(p.Model, r.In, r.Out, true))
		m.noteOutput(RoleChapters, r.Out)
	}
	if err != nil && r.In == 0 && !strings.Contains(err.Error(), "batch request") &&
		time.Since(time.UnixMilli(p.At)) < 48*time.Hour { // batches end within 24 h
		log.Warn("ai: chapters batch", "err", err) // could not ask: try again next time
		return
	}
	m.Store.DeleteKV(key)
	if err != nil {
		log.Warn("ai: chapters failed", "err", err)
		return
	}
	if n, names, err := m.saveReply(ep, r.Text, p); err != nil {
		log.Warn("ai: chapters", "err", err)
	} else {
		log.Info("ai: chapters", "model", p.Model, "chapters", n, "names", names, "waited", time.Since(time.UnixMilli(p.At)).Round(time.Second),
			"in", r.In, "out", r.Out, "cost_micros", costMicros(p.Model, r.In, r.Out, true))
	}
}

// saveReply stores a chapters-call reply: the chapters (unless only names
// were asked) and the speaker names.
// With p.Owner set (a device result from an untrusted user's own key) the
// chapters and names are that user's only, and name fixes are dropped: the
// transcript is shared.
func (m *Manager) saveReply(ep int64, text string, p pending) (chapters, names int, err error) {
	if !p.NamesOnly {
		if p.Owner != 0 {
			chs, err := ParseChapters(text, p.Starts)
			if err != nil {
				return 0, 0, fmt.Errorf("reply: %w", err)
			}
			nc := make([]store.NewChapter, 0, len(chs))
			for _, ch := range chs {
				nc = append(nc, store.NewChapter{Kind: "content", Title: ch.Title, Start: ch.Start, Confidence: 0.8})
			}
			if err := m.Store.ReplaceUserChapters(p.Owner, ep, "generated", nc); err != nil {
				return 0, 0, err
			}
			chapters = len(nc)
		} else if chapters, err = m.saveChapters(ep, text, p.Starts, p.Stamp); err != nil {
			return 0, 0, err
		}
	}
	if len(p.Speakers) > 0 {
		names = m.saveSpeakerNames(ep, text, p.Speakers, p.Owner)
	}
	switch {
	case p.Owner != 0:
		m.Store.SetKV(userDoneKey(p.doneRole(), ep, p.Owner), p.Stamp)
	case p.NamesOnly:
		m.Store.SetKV(doneKey("names", ep), p.Stamp)
	}
	return chapters, names, nil
}

// saveChapters stores a chapters reply as the episode's generated chapters.
func (m *Manager) saveChapters(ep int64, text string, starts []float64, stamp string) (int, error) {
	chs, err := ParseChapters(text, starts)
	if err != nil {
		return 0, fmt.Errorf("reply: %w", err)
	}
	nc := make([]store.NewChapter, 0, len(chs))
	for _, ch := range chs {
		nc = append(nc, store.NewChapter{Kind: "content", Title: ch.Title, Start: ch.Start, Confidence: 0.8})
	}
	if err := m.Store.ReplaceChapters(ep, "generated", nc); err != nil {
		return 0, err
	}
	m.Store.SetKV(doneKey(RoleChapters, ep), stamp)
	m.saveFixes(ep, text, stamp)
	m.changed(ep)
	return len(chs), nil
}

// BatchKey holds the admin's choice for chapters: "off" asks for them
// directly (full price, seconds) instead of by batch (half price, minutes
// to hours).
const BatchKey = "ai:batch"

// Batch reports whether chapters go by batch (the default).
func (m *Manager) Batch() bool {
	v, _ := m.Store.GetKV(BatchKey)
	return v != "off"
}

// ---------------------------------------------------------------- spend

// nearCapShare is the part of the monthly limit kept for sponsors: chapters
// stop while less than this share is left.
const nearCapShare = 10

// allowed checks a call's estimated cost against the configured monthly
// limit, counting batches still in flight at their estimate. A user's own key
// is never limited.
func (m *Manager) allowed(role string, c store.AIChoice, est int64) bool {
	if c.UserKey {
		return true
	}
	l, err := m.Store.Limits()
	if err != nil {
		return false
	}
	if cap := l.AIProviderMonthMicros[c.Provider]; cap > 0 && est > cap-m.committedBy(c.Provider) {
		return false // this provider's own monthly limit
	}
	if l.AIMonthMicros <= 0 {
		return true // no server-wide limit configured
	}
	room := l.AIMonthMicros - m.committed()
	if role == RoleChapters {
		room -= l.AIMonthMicros / nearCapShare
	}
	return est <= room
}

// committedBy is committed for one provider.
func (m *Manager) committedBy(provider string) int64 {
	var spent int64
	if us, err := m.Store.AIUsageThisMonth(0); err == nil {
		for _, u := range us {
			if u.Provider == provider && !u.OwnKey {
				spent += u.CostMicros
			}
		}
	}
	ps, _ := m.Store.KVWithPrefix(batchPrefix)
	for _, v := range ps {
		var p pending
		if json.Unmarshal([]byte(v), &p) == nil && p.Provider == provider {
			spent += p.Est
		}
	}
	return spent
}

// committed is this month's spend plus the estimates of batches in flight.
func (m *Manager) committed() int64 {
	spent, _ := m.Store.AISpentThisMonth()
	ps, _ := m.Store.KVWithPrefix(batchPrefix)
	for _, v := range ps {
		var p pending
		if json.Unmarshal([]byte(v), &p) == nil {
			spent += p.Est
		}
	}
	return spent
}

const waitPrefix = "ai:wait:"

// wait parks a job the spend limit stopped; resume queues it again later.
// provider and est (the call's estimated cost) let resume leave it parked
// while the provider's own monthly limit still has no room for it.
func (m *Manager) wait(role string, j job, provider string, est int64) {
	k := waitPrefix + role + ":" + strconv.FormatInt(j.Episode, 10)
	m.Store.SetKV(k, m.Store.Month()+":"+strconv.Itoa(j.Priority)+":"+provider+":"+strconv.FormatInt(est, 10))
	m.Log.Info("ai: paused by the spend limit", "role", role, "episode", j.Episode)
}

// resume queues parked jobs when a new month starts or the limit leaves room
// (the jobs check the exact cost again when they run).
func (m *Manager) resume() {
	ws, err := m.Store.KVWithPrefix(waitPrefix)
	if err != nil || len(ws) == 0 {
		return
	}
	l, err := m.Store.Limits()
	if err != nil {
		return
	}
	room := int64(1 << 62)
	if l.AIMonthMicros > 0 {
		room = l.AIMonthMicros - m.committed()
	}
	month := m.Store.Month()
	for k, v := range ws {
		parts := strings.SplitN(strings.TrimPrefix(k, waitPrefix), ":", 2)
		if len(parts) != 2 {
			m.Store.DeleteKV(k)
			continue
		}
		role := parts[0]
		ep, _ := strconv.ParseInt(parts[1], 10, 64)
		vs := strings.SplitN(v, ":", 4) // month:priority[:provider:estimate]
		prio := PrioNew
		if len(vs) >= 2 {
			prio, _ = strconv.Atoi(vs[1])
		}
		if len(vs) == 4 && vs[0] == month {
			est, _ := strconv.ParseInt(vs[3], 10, 64)
			if cap := l.AIProviderMonthMicros[vs[2]]; cap > 0 && est > cap-m.committedBy(vs[2]) {
				continue // that provider's own limit still has no room
			}
		}
		need := int64(0)
		if role == RoleChapters && l.AIMonthMicros > 0 {
			need = l.AIMonthMicros / nearCapShare
		}
		if vs[0] == month && room <= need {
			continue
		}
		kind := map[string]string{RoleTranscribe: JobTranscribe, RoleSponsors: JobSponsors, RoleChapters: JobChapters}[role]
		if kind == "" {
			m.Store.DeleteKV(k)
			continue
		}
		m.Store.DeleteKV(k)
		m.enqueue(kind, ep, prio)
	}
}

// Projection is this month's committed AI spend (recorded usage plus batches
// in flight) and that spend carried forward to the end of the month at the
// rate so far. The first week counts as a week, so one busy day early in the
// month does not read as a month of them.
func (m *Manager) Projection() (spent, projected int64) {
	spent = m.committed()
	now := m.Store.Now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0)
	f := float64(now.Sub(start)) / float64(end.Sub(start))
	if f < 0.25 {
		f = 0.25
	}
	return spent, int64(float64(spent) / f)
}

// PrefetchAI reports whether AI may still run ahead of time for episodes
// nobody has queued yet ("Always" shows). It stops when the projection for
// the month reaches nine tenths of the configured limit, or the month's
// spend reaches four fifths of it; queued and played episodes keep their AI
// until the limit itself. No limit configured: always.
func (m *Manager) PrefetchAI() bool {
	l, err := m.Store.Limits()
	if err != nil || l.AIMonthMicros <= 0 {
		return err == nil
	}
	spent, projected := m.Projection()
	return spent < l.AIMonthMicros*4/5 && projected < l.AIMonthMicros*9/10
}

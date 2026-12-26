// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"phon/internal/jobs"
	"phon/internal/store"
)

// Edge AI (design notes "Edge AI"): an episode that needs a transcript is first
// offered to the Apple devices of people subscribed to its show (Voz on
// the device). The server transcribes it itself at the deadline, when
// someone presses play, for shows prepared in full ("Always"), or when a
// device's result is refused.

const (
	EdgeKind        = "transcript"
	EdgeLeaseTTL    = 5 * time.Minute
	EdgeDeadlineKey = "edge:deadline_minutes" // default 120
	// EdgeAlwaysDeadlineKey: shows someone prepares in full ("Always") get a
	// shorter wait, so the episode is ready soon after it comes out.
	EdgeAlwaysDeadlineKey = "edge:always_deadline_minutes" // default 15
	JobEdgeCheck          = "ai.edgecheck"

	// A spot check compares the device's words with Parakeet's over five
	// minutes. Two good engines still disagree on some words: the eval
	// measured 11.1% WER for Voz and 15.5% for Parakeet against the
	// reference, so up to about 25% of words can differ between them. A
	// result is refused beyond 1.5 times that.
	edgeExpectedGap = 0.25
	// edgeOfflineExtension: how much longer an offer past its deadline
	// stays open, each time, while the server's speech workers are offline.
	edgeOfflineExtension = 15 * time.Minute
	edgeCheckWindow      = 300.0
)

// EdgeDeadline is how long devices get before the server does a job itself.
func (m *Manager) EdgeDeadline() time.Duration { return m.minutesKV(EdgeDeadlineKey, 120) }

// EdgeAlwaysDeadline is the same for shows someone prepares in full.
func (m *Manager) EdgeAlwaysDeadline() time.Duration { return m.minutesKV(EdgeAlwaysDeadlineKey, 15) }

func (m *Manager) minutesKV(key string, def int) time.Duration {
	if v, _ := m.Store.GetKV(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return time.Duration(n) * time.Minute
		}
	}
	return time.Duration(def) * time.Minute
}

// edgeFirst decides, at the start of a transcription, whether devices do
// it: true leaves the job to them (an offer is open or a device's result
// is in). It opens the offer when someone has a capable device.
func (m *Manager) edgeFirst(j job, asset store.Asset, lang string) bool {
	if j.Force {
		return false
	}
	ej, err := m.Store.LatestEdgeJob(j.Episode, EdgeKind)
	if err == nil {
		switch ej.Status {
		case "done":
			return true
		case "open":
			// Played while this server has no speech worker up: the offer
			// stays open, a device is the quickest way to a transcript.
			offline := j.Priority >= PrioPlay && m.serverSTTOffline(context.Background())
			if offline {
				if ej.DeadlineAt <= m.Store.Now().UnixMilli() {
					m.Store.ExtendEdgeDeadline(ej.ID, m.Store.Now().Add(edgeOfflineExtension))
				}
				return true
			}
			if j.Priority < PrioPlay {
				if m.Store.PreparedAlways(j.Episode) {
					// Became Always while on offer: the shorter wait applies.
					m.Store.CapEdgeDeadline(ej.ID, time.UnixMilli(ej.CreatedAt).Add(m.EdgeAlwaysDeadline()))
				}
				return true // still on offer; EdgeSweep takes over at the deadline
			}
			ej.Status, ej.Reason = "fallback", "played"
			m.Store.FinishEdgeJob(ej)
			m.Log.Info("ai: edge offer withdrawn, transcribing here", "episode", j.Episode, "job", ej.ID, "why", "played")
			return false
		default:
			// The server took it over. If it cannot transcribe now (its
			// speech workers are offline) and the device did not refuse the
			// work, offer it to devices again.
			if (ej.Reason != "deadline" && ej.Reason != "played") || !m.serverSTTOffline(context.Background()) {
				return false
			}
		}
	}
	// Someone is listening now: no wait, unless this server cannot
	// transcribe at the moment (its speech workers are offline).
	if j.Priority >= PrioPlay && !m.serverSTTOffline(context.Background()) {
		return false
	}
	devs, err := m.Store.EligibleEdgeDevices(j.Episode, EdgeKind, lang)
	if err != nil || len(devs) == 0 {
		return false
	}
	wait := m.EdgeDeadline()
	if m.Store.PreparedAlways(j.Episode) {
		wait = m.EdgeAlwaysDeadline()
	}
	deadline := m.Store.Now().Add(wait)
	ej, created, err := m.Store.CreateEdgeJob(j.Episode, EdgeKind, store.AssetETag(asset), lang, deadline)
	if err != nil {
		m.Log.Error("ai: edge offer", "episode", j.Episode, "err", err)
		return false
	}
	if created {
		users := map[int64]bool{}
		for _, d := range devs {
			users[d.UserID] = true
		}
		m.Log.Info("ai: offered to devices", "episode", j.Episode, "job", ej.ID, "devices", len(devs), "deadline", wait)
		if m.EdgeOffer != nil {
			for u := range users {
				m.EdgeOffer(u, ej.ID)
			}
		}
	}
	return true
}

// EdgeSweep hands jobs whose deadline has passed back to the server. Run
// it every minute or so.
func (m *Manager) EdgeSweep() {
	due, err := m.Store.DueEdgeJobs()
	if err != nil {
		m.watchWorkers()
		return
	}
	m.watchWorkers()
	if len(due) == 0 {
		return
	}
	// While no speech worker of this server is up, the offers stay open a
	// while longer, again and again: a device may still take them, and the
	// server could not do them anyway.
	if m.serverSTTOffline(context.Background()) {
		later := m.Store.Now().Add(edgeOfflineExtension)
		for _, ej := range due {
			m.Store.ExtendEdgeDeadline(ej.ID, later)
		}
		return
	}
	now := m.Store.Now().UnixMilli()
	for _, ej := range due {
		// A device that is still working on it gets until its lease runs
		// out, at most ten minutes past the deadline.
		if ej.Lease != "" && ej.LeaseExpires > now && now < ej.DeadlineAt+10*60*1000 {
			continue
		}
		ej.Status, ej.Reason = "fallback", "deadline"
		if err := m.Store.FinishEdgeJob(ej); err != nil {
			continue
		}
		m.Log.Info("ai: no device took it, transcribing here", "episode", ej.EpisodeID, "job", ej.ID)
		m.enqueue(JobTranscribe, ej.EpisodeID, PrioNew)
	}
}

// EdgeRelease hands a leased job back so the server transcribes it now,
// instead of at the deadline: the device cannot do it ("language ja" when
// Ear hears a language Voz lacks, or anything else).
func (m *Manager) EdgeRelease(userID, jobID int64, lease, reason string) error {
	ej, err := m.Store.EdgeJob(jobID)
	if err != nil {
		return err
	}
	if _, err := m.Store.EpisodeFor(userID, ej.EpisodeID); err != nil {
		return err
	}
	if lease == "" || lease != ej.Lease || ej.Status != "open" {
		return refuse(409, "lease lost")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "released"
	}
	if l, ok := strings.CutPrefix(reason, "language "); ok {
		m.Store.SetSpokenLanguage(ej.EpisodeID, language(l))
	}
	ej.Status, ej.Reason = "fallback", "released: "+reason
	if err := m.Store.FinishEdgeJob(ej); err != nil {
		return err
	}
	m.Log.Info("ai: device handed the job back, transcribing here", "episode", ej.EpisodeID, "job", ej.ID, "why", reason)
	m.enqueue(JobTranscribe, ej.EpisodeID, PrioNew)
	return nil
}

// EdgeWord is one word of a device's transcript, in seconds of the audio.
type EdgeWord struct {
	W string  `json:"w"`
	S float64 `json:"s"`
	E float64 `json:"e"`
	C float64 `json:"c,omitempty"`
	// Sp is the speaker (Who's number, any order); nil when no turn
	// covers the word. Stored ids are renumbered by talk time (speakerIDs).
	Sp *int `json:"sp,omitempty"`
}

// EdgeUpload is a device's result.
type EdgeUpload struct {
	Lease       string `json:"lease"`
	Device      string `json:"device"`
	EpisodeID   int64  `json:"episode_id"` // without a lease
	ETag        string `json:"etag"`       // the copy that was transcribed
	Engine      string `json:"engine"`
	Version     string `json:"version"`
	OS          string `json:"os"`
	DeviceClass string `json:"device_class"`
	Language    string `json:"language"`
	// SpokenLanguage is the device's Ear result (native app request 34); when
	// reliable it wins over Language.
	SpokenLanguage *struct {
		Engine     string  `json:"engine"`
		Version    string  `json:"version"`
		Language   string  `json:"language"`
		Confidence float64 `json:"confidence"`
		Reliable   bool    `json:"reliable"`
	} `json:"spoken_language"`
	StartedAt    string   `json:"started_at"`
	WallSeconds  float64  `json:"wall_seconds"`
	AudioSeconds float64  `json:"audio_seconds"`
	Charging     bool     `json:"charging"`
	EnergyJ      *float64 `json:"energy_j"`
	Payload      struct {
		Words []EdgeWord `json:"words"`
		Text  string     `json:"text"`
		// Speakers says the words carry Who's speaker numbers (words[i].sp);
		// without it the server labels speakers itself.
		Speakers *struct {
			Engine  string `json:"engine"`
			Version string `json:"version"`
			Count   int    `json:"count"`
		} `json:"speakers"`
	} `json:"payload"`
}

// EdgeError is a refused upload: 409 (lease lost, already done) or 422.
type EdgeError struct {
	Status int
	Reason string
}

func (e *EdgeError) Error() string { return e.Reason }

func refuse(status int, format string, a ...any) error {
	return &EdgeError{Status: status, Reason: fmt.Sprintf(format, a...)}
}

// EdgeResult takes a device's result for an offered job.
func (m *Manager) EdgeResult(userID, jobID int64, u EdgeUpload) error {
	ej, err := m.Store.EdgeJob(jobID)
	if err != nil {
		return err
	}
	if _, err := m.Store.EpisodeFor(userID, ej.EpisodeID); err != nil {
		return err
	}
	if u.Lease == "" || u.Lease != ej.Lease {
		return refuse(409, "lease lost")
	}
	if ej.Status == "done" {
		return refuse(409, "already done")
	}
	if ej.Status == "open" && ej.LeaseExpires <= m.Store.Now().UnixMilli() {
		// Expired but nobody else took it: still the device's.
		if _, err := m.Store.HeartbeatEdgeJob(ej.ID, u.Lease, EdgeLeaseTTL); err != nil {
			return refuse(409, "lease lost")
		}
	}
	if !m.Store.UserAIFlags(userID).Trusted {
		// Offers go to trusted users' devices only; this one lost its trust
		// while it held the lease. Its result is its user's alone and the
		// server does the shared transcript itself.
		ej.Status, ej.Reason = "fallback", "device user not trusted"
		m.Store.FinishEdgeJob(ej)
		m.enqueue(JobTranscribe, ej.EpisodeID, PrioNew)
		u.EpisodeID = ej.EpisodeID
		return m.acceptPrivate(userID, u)
	}
	err = m.acceptEdge(ej, u)
	var ee *EdgeError
	if errors.As(err, &ee) && ee.Status == 422 && ej.Status == "open" {
		ej.Status, ej.Reason = "fallback", ee.Reason
		m.Store.FinishEdgeJob(ej)
		m.Log.Info("ai: device result refused, transcribing here", "episode", ej.EpisodeID, "job", ej.ID, "why", ee.Reason,
			"engine", u.Engine, "version", u.Version)
		m.enqueue(JobTranscribe, ej.EpisodeID, PrioNew)
	}
	return err
}

// EdgeSelfResult takes a transcript a device made for its own user without
// an offer (design notes ON-DEVICE): the episode and the copy identify it. One
// made from another fetch of the audio is aligned to the server's copy.
// Only the admin's, a covered or a trusted user's transcript is shared;
// anyone else's applies to them only (acceptPrivate).
func (m *Manager) EdgeSelfResult(userID int64, u EdgeUpload) error {
	if u.EpisodeID == 0 {
		return refuse(422, "episode_id is required without a lease")
	}
	if _, err := m.Store.EpisodeFor(userID, u.EpisodeID); err != nil {
		return err
	}
	if !m.Store.UserAIFlags(userID).Trusted {
		return m.acceptPrivate(userID, u)
	}
	if prev, err := m.Store.LatestEdgeJob(u.EpisodeID, EdgeKind); err == nil && prev.Status == "done" {
		return refuse(409, "already done")
	}
	asset, err := m.Store.Asset(u.EpisodeID)
	if err != nil {
		return refuse(422, "the server has no copy of this episode yet")
	}
	lang := ""
	if actx, err := m.Store.AIContextFor(u.EpisodeID); err == nil {
		lang = language(actx.Language)
	}
	ej, _, err := m.Store.CreateEdgeJob(u.EpisodeID, EdgeKind, store.AssetETag(asset), lang, m.Store.Now().Add(m.EdgeDeadline()))
	if err != nil {
		return err
	}
	if u.ETag != "" && u.ETag != ej.AudioETag {
		words, err := m.alignToServer(u.EpisodeID, u.Payload.Words)
		if err != nil {
			return err
		}
		u.Payload.Words = words
		u.AudioSeconds = asset.Duration
	}
	u.ETag = ej.AudioETag
	wasOpen := ej.Status == "open"
	if err := m.acceptEdge(ej, u); err != nil {
		if wasOpen {
			m.Store.NoteEdgeRejection(ej.ID, err.Error())
		}
		return err
	}
	return nil
}

// acceptPrivate stores a device transcript for its user only: the user is
// not the admin, covered or trusted. It changes nothing shared (no edge
// job, spoken language, speaker names, profanity count or word spans) and
// starts nothing that costs money (no spot check, speaker labels or AI
// jobs). A timed shared transcript wins for everyone, so with one in there
// is nothing to do.
func (m *Manager) acceptPrivate(userID int64, u EdgeUpload) error {
	ep := u.EpisodeID
	if t, err := m.Store.Transcript(ep, ""); err == nil && t.Timed {
		return refuse(409, "already done")
	}
	asset, err := m.Store.Asset(ep)
	if err != nil {
		return refuse(422, "the server has no copy of this episode yet")
	}
	if u.ETag != "" && u.ETag != store.AssetETag(asset) {
		// Aligning needs the server's own transcript, which would win anyway.
		return refuse(422, "different copy: the server has no transcript of its own copy to align it to yet")
	}
	dur, err := m.checkEdge(EdgeKind, ep, store.AssetETag(asset), u)
	if err != nil {
		return err
	}
	lang := ""
	if actx, err := m.Store.AIContextFor(ep); err == nil {
		lang = language(actx.Language)
	}
	if sl := u.SpokenLanguage; sl != nil && sl.Reliable && language(sl.Language) != "" {
		u.Language = sl.Language
	}
	if l := language(u.Language); l != "" {
		lang = l
	}
	b, _ := json.Marshal(wordsToSegments(u.Payload.Words))
	engine := strings.TrimSpace(u.Engine + " " + u.Version)
	if err := m.Store.PutUserTranscript(userID, ep, engine, lang, b); err != nil {
		return err
	}
	m.Log.Info("ai: transcript from a device, for its user only", "episode", ep, "user", userID, "engine", engine,
		"class", u.DeviceClass, "audio_s", int(dur), "wall_s", int(u.WallSeconds), "words", len(u.Payload.Words))
	if m.Changed != nil {
		m.Changed(userID)
	}
	return nil
}

// checkEdge runs the checks every device transcript gets: an accepted
// engine, the server's current copy (etag), no timed publisher transcript
// and sane words. It returns the audio length.
func (m *Manager) checkEdge(kind string, ep int64, etag string, u EdgeUpload) (float64, error) {
	if !m.Store.EdgeAccepts(kind, u.Engine, u.Version) {
		return 0, refuse(422, "engine %s %s is not accepted", u.Engine, u.Version)
	}
	asset, err := m.Store.Asset(ep)
	if err != nil || store.AssetETag(asset) != etag || (u.ETag != "" && u.ETag != etag) {
		return 0, refuse(422, "stale copy")
	}
	if t, err := m.Store.Transcript(ep, store.TranscriptFeed); err == nil && t.Timed {
		return 0, refuse(422, "the publisher's transcript is used")
	}
	dur := asset.Duration
	if dur <= 0 {
		dur = u.AudioSeconds
	}
	if reason := checkWords(u.Payload.Words, dur); reason != "" {
		return 0, refuse(422, "%s", reason)
	}
	return dur, nil
}

// acceptEdge checks a shared result and stores it.
func (m *Manager) acceptEdge(ej store.EdgeJob, u EdgeUpload) error {
	dur, err := m.checkEdge(ej.Kind, ej.EpisodeID, ej.AudioETag, u)
	if err != nil {
		return err
	}
	// language is what the device's Ear heard; the feed's is only a hint.
	lang := ej.Language
	if sl := u.SpokenLanguage; sl != nil && sl.Reliable && language(sl.Language) != "" {
		u.Language = sl.Language
	}
	if l := language(u.Language); l != "" {
		lang = l
		m.Store.SetSpokenLanguage(ej.EpisodeID, l)
	}
	b, _ := json.Marshal(wordsToSegments(u.Payload.Words))
	engine := strings.TrimSpace(u.Engine + " " + u.Version)
	if err := m.Store.PutTranscript(ej.EpisodeID, store.TranscriptSTT, engine, lang, b); err != nil {
		return err
	}
	wasOpen := ej.Status == "open"
	ej.Status, ej.Reason = "done", ""
	ej.Engine, ej.Version, ej.DeviceClass = u.Engine, u.Version, u.DeviceClass
	ej.WallSeconds, ej.AudioSeconds = u.WallSeconds, u.AudioSeconds
	if err := m.Store.FinishEdgeJob(ej); err != nil {
		return err
	}
	n := m.Store.EdgeAccepted(ej.Kind, u.Engine, u.Version)
	m.Log.Info("ai: transcript from a device", "episode", ej.EpisodeID, "job", ej.ID, "engine", engine, "class", u.DeviceClass,
		"audio_s", int(dur), "wall_s", int(u.WallSeconds), "words", len(u.Payload.Words), "late", !wasOpen)
	// The first ten results of an engine version, then one in twenty, are
	// checked against the server's own transcription of five minutes.
	if n <= 10 || rand.IntN(20) == 0 {
		m.Jobs.Enqueue(JobEdgeCheck, edgeCheck{Episode: ej.EpisodeID, Job: ej.ID}, store.JobOptions{
			Dedupe: fmt.Sprintf("%s:%d", JobEdgeCheck, ej.ID), Priority: 10, MaxAttempts: 3})
	}
	if u.Payload.Speakers != nil && hasWordSpeakers(u.Payload.Words) {
		if err := m.storeSpeakers(ej.EpisodeID, nil, u.Payload.Words); err != nil {
			m.Log.Warn("ai: device speaker labels not stored", "episode", ej.EpisodeID, "err", err)
		}
	} else {
		m.speakersJob(ej.EpisodeID) // before textJobs: chapters wait for speaker labels
	}
	m.changed(ej.EpisodeID)
	m.textJobs(job{Episode: ej.EpisodeID, Priority: PrioNew})
	return nil
}

// checkWords runs the sanity checks every upload gets; "" when it passes.
func checkWords(ws []EdgeWord, dur float64) string {
	if len(ws) == 0 {
		return "no words"
	}
	if dur <= 0 {
		return "unknown audio length"
	}
	prev := -1.0
	for i, w := range ws {
		if w.E < w.S || w.S < 0 || math.IsNaN(w.S) || math.IsNaN(w.E) {
			return fmt.Sprintf("word %d has bad timings", i)
		}
		if w.S < prev-0.05 {
			return fmt.Sprintf("timings go backwards at word %d", i)
		}
		if w.E > dur+2 {
			return fmt.Sprintf("word %d ends after the audio", i)
		}
		prev = w.S
	}
	if wpm := float64(len(ws)) / (dur / 60); wpm < 60 || wpm > 260 {
		return fmt.Sprintf("%.0f words a minute is outside 60-260", wpm)
	}
	// Long silences: at most 2% of the audio in gaps over 30 s.
	var gaps float64
	add := func(g float64) {
		if g > 30 {
			gaps += g
		}
	}
	add(ws[0].S)
	for i := 1; i < len(ws); i++ {
		add(ws[i].S - ws[i-1].E)
	}
	add(dur - ws[len(ws)-1].E)
	if gaps > 0.02*dur {
		return fmt.Sprintf("%.0f s of the audio has no words", gaps)
	}
	return ""
}

// edgeSegment is a stored transcript segment with its words (the same
// shape as Parakeet's).
type edgeSegment struct {
	Start     float64      `json:"start"`
	End       float64      `json:"end"`
	Text      string       `json:"text"`
	SpeakerID string       `json:"speaker_id,omitempty"`
	Words     []edgeSegWrd `json:"words,omitempty"`
}
type edgeSegWrd struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Sp    *int    `json:"sp,omitempty"` // the device's raw speaker number
}

func hasWordSpeakers(ws []EdgeWord) bool {
	for _, w := range ws {
		if w.Sp != nil {
			return true
		}
	}
	return false
}

// wordsToSegments groups words into segments: where the speaker changes,
// at pauses over a second, at a sentence end after eight words, or at
// thirty words. Words with speaker numbers give segments a speaker_id.
func wordsToSegments(ws []EdgeWord) []edgeSegment {
	ids := speakerIDs(ws)
	spk := func(w EdgeWord) string {
		if w.Sp == nil {
			return ""
		}
		return ids[*w.Sp]
	}
	var out []edgeSegment
	var cur *edgeSegment
	for i, w := range ws {
		if cur == nil {
			out = append(out, edgeSegment{Start: w.S, SpeakerID: spk(w)})
			cur = &out[len(out)-1]
		}
		cur.Words = append(cur.Words, edgeSegWrd{Word: w.W, Start: w.S, End: w.E})
		cur.End = w.E
		last := i == len(ws)-1
		pause := !last && (ws[i+1].S-w.E > 1.0 || (spk(ws[i+1]) != cur.SpeakerID && spk(ws[i+1]) != ""))
		end := strings.HasSuffix(w.W, ".") || strings.HasSuffix(w.W, "?") || strings.HasSuffix(w.W, "!")
		if last || pause || (end && len(cur.Words) >= 8) || len(cur.Words) >= 30 {
			parts := make([]string, len(cur.Words))
			for k, x := range cur.Words {
				parts[k] = x.Word
			}
			cur.Text = strings.Join(parts, " ")
			cur = nil
		}
	}
	return out
}

// ---------------------------------------------------------------- spot checks

type edgeCheck struct {
	Episode int64 `json:"episode"`
	Job     int64 `json:"job"`
}

// runEdgeCheck transcribes five minutes of the server's copy here and
// compares the words with the device's. A result that differs too much is
// replaced by the server's own transcription; three failures in a row
// suspend the engine version.
func (m *Manager) runEdgeCheck(ctx context.Context, payload json.RawMessage) error {
	var c edgeCheck
	if err := json.Unmarshal(payload, &c); err != nil {
		return jobs.Permanent(err)
	}
	ej, err := m.Store.EdgeJob(c.Job)
	if err != nil || ej.Status != "done" {
		return nil
	}
	asset, err := m.Store.Asset(c.Episode)
	if err != nil || store.AssetETag(asset) != ej.AudioETag {
		return nil
	}
	choice, err := m.Store.ResolveAI(0, RoleTranscribe)
	if err != nil || choice.Provider != "desertant" || sttMicrosPerSecond(choice.BaseURL, choice.Model) != 0 {
		return nil // only checked with a local model: a spot check must cost nothing
	}
	t, err := m.Store.Transcript(c.Episode, store.TranscriptSTT)
	if err != nil {
		return nil
	}
	var segs []edgeSegment
	json.Unmarshal(t.Segments, &segs)
	from := math.Max(0, asset.Duration/2-edgeCheckWindow/2)
	to := math.Min(asset.Duration, from+edgeCheckWindow)
	var dev []string
	for _, w := range segWords(segs) {
		if w.S >= from && w.S < to {
			dev = append(dev, w.W)
		}
	}
	dir, err := os.MkdirTemp("", "phon-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	clip := filepath.Join(dir, "clip.wav")
	cmd := exec.CommandContext(ctx, m.FFmpeg, "-nostdin", "-v", "error", "-ss", fmt.Sprintf("%.2f", from), "-t", fmt.Sprintf("%.2f", to-from),
		"-i", asset.Path, "-vn", "-ac", "1", "-ar", "16000", clip)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ai: cut spot-check clip: %v %s", err, out)
	}
	device, why := m.Store.AIDeviceFor(c.Episode)
	if w := workerFor(choice.BaseURL); w != "" && !m.workers().Status(ctx, w).Up() {
		return jobs.Later(fmt.Errorf("%w: %s is offline", errWorkersOffline, w), m.offlineWait(ctx, w))
	}
	done := m.workers().Sending(choice.BaseURL)
	srvOut, err := transcribeFile(ctx, m.HTTP, m.FFmpeg, choice.BaseURL, choice.Key, choice.Model, language(t.Language), clip,
		sttExtra{Device: device})
	done()
	m.Store.RecordVozCall(c.Episode, "spotcheck", choice.Model, device, why)
	if isUnreachable(err) {
		if w := workerFor(choice.BaseURL); w != "" {
			m.workers().MarkOffline(w, err)
			return jobs.Later(err, m.offlineWait(ctx, w))
		}
	}
	if err != nil {
		return err
	}
	var ref []string
	for _, s := range srvOut.Segs {
		ref = append(ref, strings.Fields(s.Text)...)
	}
	if len(ref) < 50 {
		return nil // too little speech in the window to judge
	}
	diff := wordDiff(ref, dev)
	pass := diff <= 1.5*edgeExpectedGap
	suspended := m.Store.EdgeSpotCheck(ej.Kind, ej.Engine, ej.Version, pass)
	m.Log.Info("ai: spot check of a device transcript", "episode", c.Episode, "job", ej.ID, "engine", ej.Engine+" "+ej.Version,
		"words_differ", fmt.Sprintf("%.1f%%", diff*100), "pass", pass, "suspended", suspended)
	if !pass {
		ej.Status, ej.Reason = "fallback", fmt.Sprintf("spot check: %.0f%% of words differ", diff*100)
		m.Store.FinishEdgeJob(ej)
		m.Jobs.Enqueue(JobTranscribe, job{Episode: c.Episode, Priority: PrioNew, Force: true}, store.JobOptions{
			Dedupe: fmt.Sprintf("%s:%d:force", JobTranscribe, c.Episode), Priority: PrioNew, MaxAttempts: 4})
	}
	return nil
}

// segWords returns a stored transcript's words; a segment without word
// times gets its words spread evenly over it.
func segWords(segs []edgeSegment) []EdgeWord {
	var out []EdgeWord
	for _, s := range segs {
		if len(s.Words) > 0 {
			for _, w := range s.Words {
				out = append(out, EdgeWord{W: w.Word, S: w.Start, E: w.End})
			}
			continue
		}
		f := strings.Fields(s.Text)
		step := (s.End - s.Start) / math.Max(1, float64(len(f)))
		for i, w := range f {
			out = append(out, EdgeWord{W: w, S: s.Start + float64(i)*step, E: s.Start + float64(i+1)*step})
		}
	}
	return out
}

// norm lowercases a word and drops punctuation, for comparing transcripts.
func norm(w string) string {
	return strings.ToLower(strings.TrimFunc(w, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r > 127)
	}))
}

// wordDiff is the word error rate of hyp against ref (edit distance over
// normalized words, divided by the reference's length).
func wordDiff(ref, hyp []string) float64 {
	r := make([]string, 0, len(ref))
	for _, w := range ref {
		if n := norm(w); n != "" {
			r = append(r, n)
		}
	}
	h := make([]string, 0, len(hyp))
	for _, w := range hyp {
		if n := norm(w); n != "" {
			h = append(h, n)
		}
	}
	if len(r) == 0 {
		return 0
	}
	prev := make([]int, len(h)+1)
	cur := make([]int, len(h)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(r); i++ {
		cur[0] = i
		for j := 1; j <= len(h); j++ {
			sub := prev[j-1]
			if r[i-1] != h[j-1] {
				sub++
			}
			cur[j] = min(sub, prev[j]+1, cur[j-1]+1)
		}
		prev, cur = cur, prev
	}
	return float64(prev[len(h)]) / float64(len(r))
}

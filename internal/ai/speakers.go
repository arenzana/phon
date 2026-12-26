// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"phon/internal/jobs"
	"phon/internal/store"
)

// Speaker labels (design notes "Edge AI": Desert Ant Who). After our own
// transcript is stored, Who says who speaks when; each word gets the
// speaker of the turn around it. A timed publisher transcript is labelled
// the same way, segment by segment (applyFeedTurns, feedspeakers.go). Speakers under 1% of the talk time are
// dropped first (phantom clusters; their words fall to the nearest turn).
// Speakers are numbered by talk time ("s1" talks most), so a show's main
// host is usually "s1" in every episode. The chapters call, which runs
// after this, names them (By "ai"). Used for shading and names in the
// transcript view only, never for attributed quotes.

// MinSpeakerShare is the smallest share of the talk time a speaker keeps
// (Who's keepingSpeakers(minimumShare: 0.01)).
const MinSpeakerShare = 0.01

const JobSpeakers = "ai.speakers"

func (m *Manager) speakersJob(episodeID int64) {
	m.Jobs.Enqueue(JobSpeakers, job{Episode: episodeID}, store.JobOptions{
		Dedupe: fmt.Sprintf("%s:%d", JobSpeakers, episodeID), Priority: 20, MaxAttempts: 3})
}

// Relabel runs speaker labels again on our own transcript, then the
// chapters call (chapters and names, or names only), even when they ran
// before. Costs one Who call and one chapters call.
func Relabel(st *store.Store, episodeID int64) error {
	st.DeleteKV(doneKey(RoleChapters, episodeID))
	st.DeleteKV(doneKey("names", episodeID))
	return st.Enqueue(JobSpeakers, job{Episode: episodeID, Force: true}, store.JobOptions{
		Dedupe: fmt.Sprintf("%s:%d", JobSpeakers, episodeID), Priority: 20, MaxAttempts: 3})
}

// Why a transcript has no speaker labels, kept until labels are stored
// (store.SetNoSpeakersReason) and counted in GET /api/admin/ai.
const (
	noSpeakersNoVoz        = "no diarizer: Voz is not configured (PHON_VOZ_URL)"
	noSpeakersNoDevice     = "no end-user device known for the episode (Desert Ant needs a device id)"
	noSpeakersNoAudio      = "no audio copy on the server (diarizing needs it)"
	noSpeakersOffline      = "waiting: Voz is offline"
	noSpeakersNoWho        = "Voz answered without diarization (Who unavailable)"
	noSpeakersNoTurns      = "Who found no speakers"
	noSpeakersQueued       = "queued"
	noSpeakersFailedPfx    = "diarization failed: "
	noSpeakersLabelFailPfx = "labelling failed: "
)

func (m *Manager) runSpeakers(ctx context.Context, payload json.RawMessage) error {
	j, err := decode(payload)
	if err != nil {
		return err
	}
	// Chapters wait while this job is open (they name the speakers); queue
	// them when it ends, however it ends. A little later, so this job is
	// no longer open when they start.
	defer m.enqueueAfter(JobChapters, j.Episode, PrioNew-1, 10*time.Second)
	// A timed publisher transcript is labelled when there is one (its text
	// stays the publisher's), else our own.
	source := m.Store.SpeakerSource(j.Episode)
	t, err := m.Store.RawTranscript(j.Episode, source)
	if err != nil || !t.Timed {
		return nil
	}
	var segs []map[string]any
	if json.Unmarshal(t.Segments, &segs) != nil || len(segs) == 0 || (hasSpeakers(segs) && !j.Force) {
		return nil // a device's labels came with it
	}
	if source == store.TranscriptFeed && publisherNamed(segs) {
		return nil // the publisher says who speaks
	}
	// Every way out without labels records why, for the admin.
	why := func(reason string) { m.Store.SetNoSpeakersReason(j.Episode, reason) }
	asset, err := m.Store.Asset(j.Episode)
	if err != nil {
		why(noSpeakersNoAudio)
		return nil
	}
	// Whatever transcribed the episode (Voz, the Parakeet fallback, a device,
	// Parakeet before Voz was set up), Who labels it when Voz is configured.
	c, err := m.Store.ResolveAI(0, RoleTranscribe)
	if err != nil || c.Provider != "desertant" {
		why(noSpeakersNoVoz)
		m.Log.Info("ai: no speaker labels: Voz is not configured", "episode", j.Episode)
		return nil
	}
	device, dwhy := m.Store.AIDeviceFor(j.Episode)
	if device == "" {
		why(noSpeakersNoDevice)
		m.Log.Info("ai: no speaker labels: no end-user device known for this episode", "episode", j.Episode)
		return nil
	}
	// Voz down: wait for it (chapters wait too: they name the speakers).
	if w := workerFor(c.BaseURL); w != "" && !m.workers().Status(ctx, w).Up() {
		why(noSpeakersOffline)
		return jobs.Later(fmt.Errorf("%w: %s is offline", errWorkersOffline, w), m.offlineWait(ctx, w))
	}
	done := m.workers().Sending(c.BaseURL)
	turns, err := diarizeFile(ctx, m.HTTP, c.BaseURL, c.Key, device, asset.Path)
	done()
	m.Store.RecordVozCall(j.Episode, "diarize", "who", device, dwhy)
	if errors.Is(err, errNoDiarization) {
		why(noSpeakersNoWho)
		m.Log.Warn("ai: no speaker labels: Voz has no diarization", "episode", j.Episode)
		return nil
	}
	if isUnreachable(err) {
		if w := workerFor(c.BaseURL); w != "" {
			why(noSpeakersOffline)
			m.workers().MarkOffline(w, err)
			return jobs.Later(err, m.offlineWait(ctx, w))
		}
	}
	if err != nil {
		why(noSpeakersFailedPfx + clip(err.Error(), 200))
		return err
	}
	turns = dropMinorSpeakers(turns, MinSpeakerShare)
	if len(turns) == 0 {
		why(noSpeakersNoTurns)
		return nil
	}
	// Diarizing takes minutes: if a new transcript was stored meanwhile,
	// these labels belong to the old words. Writing them would bring the
	// old words back; label the new ones instead.
	if now, err := m.Store.RawTranscript(j.Episode, source); err != nil || now.CreatedAt != t.CreatedAt {
		return errors.New("ai: the transcript changed while diarizing; labelling the new one") // retried
	}
	apply := m.applyTurns
	if source == store.TranscriptFeed {
		apply = m.applyFeedTurns
	}
	if err := apply(j.Episode, t.Segments, turns); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if errors.Is(err, store.ErrChanged) {
			// Name fixes landed meanwhile: retried, labelling the fixed words.
			return errors.New("ai: the transcript changed while diarizing; labelling the new one")
		}
		why(noSpeakersLabelFailPfx + clip(err.Error(), 200))
		return jobs.Permanent(err)
	}
	m.Log.Info("ai: speaker labels", "episode", j.Episode, "turns", len(turns))
	m.changed(j.Episode)
	return nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Diarize queues speaker labels for an episode whose own transcript has
// none (phon ai diarize --missing). Unlike Relabel it keeps the chapters:
// the chapters call that follows sees chapters already made for this
// transcript and only names the speakers (chaptersInput). The transcript's
// text and timings stay as they are; only speaker ids are added.
func Diarize(st *store.Store, episodeID int64) error {
	st.DeleteKV(doneKey("names", episodeID))
	if err := st.Enqueue(JobSpeakers, job{Episode: episodeID}, store.JobOptions{
		Dedupe: fmt.Sprintf("%s:%d", JobSpeakers, episodeID), Priority: 20, MaxAttempts: 3}); err != nil {
		return err
	}
	st.SetNoSpeakersReason(episodeID, noSpeakersQueued)
	return nil
}

func segmentsHaveSpeakers(b []byte) bool {
	var segs []map[string]any
	return json.Unmarshal(b, &segs) == nil && hasSpeakers(segs)
}

// publisherNamed: a publisher's segments carry their own speaker names.
func publisherNamed(segs []map[string]any) bool {
	for _, s := range segs {
		if v, _ := s["speaker"].(string); strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func hasSpeakers(segs []map[string]any) bool {
	for _, s := range segs {
		if v, _ := s["speaker_id"].(string); v != "" {
			return true
		}
	}
	return false
}

// applyTurns labels our transcript with Who's turns: each word gets the
// speaker of the shortest turn around it, segments split where the speaker
// changes, and speakers are numbered by talk time (speakerIDs). A
// transcript without word timings (Parakeet's segments) keeps its segments
// as they are: each gets the speaker it overlaps most (applySegmentTurns).
func (m *Manager) applyTurns(episodeID int64, segmentsJSON []byte, turns []Turn) error {
	var segs []edgeSegment
	if err := json.Unmarshal(segmentsJSON, &segs); err != nil {
		return err
	}
	if !segsHaveWords(segs) {
		return m.applySegmentTurns(episodeID, segmentsJSON, segs, turns)
	}
	var words []EdgeWord
	for _, w := range segWords(segs) {
		sp := speakerAt((w.S+w.E)/2, turns)
		w.Sp = &sp
		if sp < 0 {
			w.Sp = nil
		}
		words = append(words, w)
	}
	return m.storeSpeakers(episodeID, segmentsJSON, words)
}

func segsHaveWords(segs []edgeSegment) bool {
	for _, s := range segs {
		if len(s.Words) > 0 {
			return true
		}
	}
	return false
}

// applySegmentTurns adds a speaker_id to each segment and changes nothing
// else: text, times and any other field stay, and no word timings are made
// up.
func (m *Manager) applySegmentTurns(episodeID int64, segmentsJSON []byte, segs []edgeSegment, turns []Turn) error {
	var raw []map[string]json.RawMessage
	if err := json.Unmarshal(segmentsJSON, &raw); err != nil || len(raw) != len(segs) {
		return fmt.Errorf("ai: segments: %v", err)
	}
	// One pseudo-word per segment, so speakers are numbered by talk time
	// the same way as word-level transcripts.
	ws := make([]EdgeWord, len(segs))
	for i, s := range segs {
		ws[i] = EdgeWord{S: s.Start, E: s.End}
		if sp := segmentSpeaker(s.Start, s.End, turns); sp >= 0 {
			ws[i].Sp = &sp
		}
	}
	ids := speakerIDs(ws)
	for i := range segs {
		if ws[i].Sp == nil {
			continue
		}
		id := ids[*ws[i].Sp]
		segs[i].SpeakerID = id
		b, _ := json.Marshal(id)
		raw[i]["speaker_id"] = b
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return m.putSpeakers(episodeID, store.TranscriptSTT, segmentsJSON, b, m.speakerNames(episodeID, segs))
}

// segmentSpeaker is the speaker whose turns overlap [start, end] most, or
// the speaker at its middle (speakerAt) when no turn overlaps it.
func segmentSpeaker(start, end float64, turns []Turn) int {
	over := map[int]float64{}
	best, bestD := -1, 0.0
	for _, t := range turns {
		d := min(end, t.End) - max(start, t.Start)
		if d <= 0 {
			continue
		}
		over[t.Speaker] += d
		if over[t.Speaker] > bestD || (over[t.Speaker] == bestD && t.Speaker < best) {
			best, bestD = t.Speaker, over[t.Speaker]
		}
	}
	if best >= 0 {
		return best
	}
	return speakerAt((start+end)/2, turns)
}

// storeSpeakers stores words that carry speaker numbers as our transcript,
// split by speaker, with automatic names.
// base: the segments the words came from (nil: replace whatever is stored).
func (m *Manager) storeSpeakers(episodeID int64, base []byte, words []EdgeWord) error {
	out := wordsToSegments(words)
	b, _ := json.Marshal(out)
	return m.putSpeakers(episodeID, store.TranscriptSTT, base, b, m.speakerNames(episodeID, out))
}

// speakerNames are the automatic names for labelled segments (autoNames).
func (m *Manager) speakerNames(episodeID int64, segs []edgeSegment) map[string]store.SpeakerName {
	var people, author []string
	if actx, err := m.Store.AIContextFor(episodeID); err == nil {
		people = actx.People
		if a := strings.TrimSpace(actx.ShowAuthor); a != "" {
			author = []string{a} // matched only when a speaker says the name
		}
	}
	return autoNames(segs, people, author)
}

// speakerAt is the speaker of the shortest turn covering t, or of the
// nearest turn within a second; -1 when there is none.
func speakerAt(t float64, turns []Turn) int {
	who, span := -1, 1e18
	near, nearD := -1, 1.0
	for _, x := range turns {
		if x.Start <= t && t <= x.End {
			if d := x.End - x.Start; d < span {
				who, span = x.Speaker, d
			}
		} else if d := max(x.Start-t, t-x.End); d <= nearD {
			near, nearD = x.Speaker, d
		}
	}
	if who >= 0 {
		return who
	}
	return near
}

// speakerIDs numbers speakers by talk time (the time of their words): the
// one who talks most is s1. Ties go to the one heard first.
func speakerIDs(words []EdgeWord) map[int]string {
	talk, first := map[int]float64{}, map[int]int{}
	var order []int
	for i, w := range words {
		if w.Sp == nil {
			continue
		}
		if _, ok := first[*w.Sp]; !ok {
			first[*w.Sp] = i
			order = append(order, *w.Sp)
		}
		talk[*w.Sp] += max(w.E-w.S, 0.01)
	}
	sort.SliceStable(order, func(a, b int) bool { return talk[order[a]] > talk[order[b]] })
	ids := make(map[int]string, len(order))
	for i, sp := range order {
		ids[sp] = "s" + strconv.Itoa(i+1)
	}
	return ids
}

// dropMinorSpeakers removes the turns of speakers with under `share` of
// the total turn time.
func dropMinorSpeakers(turns []Turn, share float64) []Turn {
	talk := map[int]float64{}
	total := 0.0
	for _, t := range turns {
		d := max(t.End-t.Start, 0)
		talk[t.Speaker] += d
		total += d
	}
	if total == 0 {
		return turns
	}
	out := turns[:0:0]
	for _, t := range turns {
		if talk[t.Speaker]/total >= share {
			out = append(out, t)
		}
	}
	return out
}

// autoNames names speakers from the feed's people: someone who says "I'm
// Casey" or "this is Marco Arment" where the feed lists that person, and
// the feed's only person when there is one speaker.
func autoNames(segs []edgeSegment, people, also []string) map[string]store.SpeakerName {
	out := map[string]store.SpeakerName{}
	if len(people)+len(also) == 0 {
		return out
	}
	speakers := map[string]bool{}
	for _, sg := range segs {
		if sg.SpeakerID != "" {
			speakers[sg.SpeakerID] = true
		}
	}
	if len(speakers) == 1 && len(people) == 1 {
		for id := range speakers {
			out[id] = store.SpeakerName{Name: people[0], By: "only"}
		}
		return out
	}
	taken := map[string]bool{}
	for _, sg := range segs {
		if sg.SpeakerID == "" || out[sg.SpeakerID].Name != "" {
			continue
		}
		if p := store.IntroducedAs(sg.Text, append(append([]string{}, people...), also...)); p != "" && !taken[p] {
			out[sg.SpeakerID] = store.SpeakerName{Name: p, By: "intro"}
			taken[p] = true
		}
	}
	return out
}

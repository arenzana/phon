// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"phon/internal/jobs"
	"phon/internal/store"
)

// Voice summaries (store/voices.go): once an episode's speakers are
// labelled, Parakeet makes one voice summary per speaker from up to a minute
// of their clearest speech, so the names a listener gives can be carried to
// the show's other episodes by voice. Only that speech is sent, cut out
// here (voiceclip.go); the summaries never leave the server.

const JobVoices = "ai.voices"

// Per speaker: segments of at least voiceSpanMin seconds, trimmed by
// voiceSpanTrim at each end (where a turn may hold the other voice), longest
// first, up to voiceSpanTotal seconds.
const (
	voiceSpanMin   = 2.5
	voiceSpanTrim  = 0.25
	voiceSpanTotal = 60.0
)

func (m *Manager) voicesJob(episodeID int64) {
	if store.ParakeetURL == "" {
		return
	}
	m.Jobs.Enqueue(JobVoices, job{Episode: episodeID}, store.JobOptions{
		Dedupe: fmt.Sprintf("%s:%d", JobVoices, episodeID), Priority: 10, MaxAttempts: 3})
}

// QueueVoices queues voice summaries for an episode (phon ai voices).
func QueueVoices(st *store.Store, episodeID int64) error {
	return st.Enqueue(JobVoices, job{Episode: episodeID}, store.JobOptions{
		Dedupe: fmt.Sprintf("%s:%d", JobVoices, episodeID), Priority: 10, MaxAttempts: 3})
}

// putSpeakers stores speaker labels, then queues their voice summaries.
func (m *Manager) putSpeakers(episodeID int64, source string, base, segmentsJSON []byte, names map[string]store.SpeakerName) error {
	if err := m.Store.PutSpeakers(episodeID, source, base, segmentsJSON, names); err != nil {
		return err
	}
	m.voicesJob(episodeID)
	return nil
}

func (m *Manager) runVoices(ctx context.Context, payload json.RawMessage) error {
	j, err := decode(payload)
	if err != nil {
		return err
	}
	if store.ParakeetURL == "" {
		return nil
	}
	// The labelled transcript, its times on Phon's copy (a publisher's are
	// moved past inserted ads); the stored segments say which labels these are.
	source := m.Store.SpeakerSource(j.Episode)
	raw, err := m.Store.RawTranscript(j.Episode, source)
	if err != nil {
		return nil
	}
	t, err := m.Store.Transcript(j.Episode, source)
	if err != nil {
		return nil
	}
	spans := voiceSpans(t.Segments)
	if len(spans) == 0 {
		return nil
	}
	asset, err := m.Store.Asset(j.Episode)
	if err != nil {
		return nil // no audio copy any more
	}
	if w := workerFor(store.ParakeetURL); w != "" && !m.workers().Status(ctx, w).Up() {
		return jobs.Later(fmt.Errorf("%w: %s is offline", errWorkersOffline, w), m.offlineWait(ctx, w))
	}
	// Only the speech the summaries use goes up, not the episode.
	dir, err := os.MkdirTemp("", "phon-voices-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	clip, clipSpans, err := voiceClip(ctx, m.FFmpeg, asset.Path, dir, spans)
	if err != nil {
		return err
	}
	done := m.workers().Sending(store.ParakeetURL)
	vs, err := voiceFile(ctx, m.HTTP, store.ParakeetURL, store.WorkerToken, clip, clipSpans)
	done()
	if errors.Is(err, errNoVoiceModel) {
		m.Log.Info("ai: no voice summaries: Parakeet has no speaker model", "episode", j.Episode)
		return nil
	}
	if isUnreachable(err) {
		if w := workerFor(store.ParakeetURL); w != "" {
			m.workers().MarkOffline(w, err)
			return jobs.Later(err, m.offlineWait(ctx, w))
		}
	}
	if err != nil {
		return err
	}
	switch err := m.Store.PutEpisodeVoices(j.Episode, raw.Segments, vs); {
	case errors.Is(err, store.ErrChanged), errors.Is(err, store.ErrNotFound):
		return nil // labelled again meanwhile: that queued its own summaries
	case err != nil:
		return err
	}
	m.Log.Info("ai: voice summaries", "episode", j.Episode, "speakers", len(vs))
	m.changed(j.Episode) // names by voice may appear
	return nil
}

// voiceSpans picks each speaker's speech for a voice summary from labelled
// segments: speaker id -> [[start, end], ...].
func voiceSpans(segmentsJSON []byte) map[string][][2]float64 {
	var segs []struct {
		Start   float64 `json:"start"`
		End     float64 `json:"end"`
		Speaker string  `json:"speaker_id"`
	}
	if json.Unmarshal(segmentsJSON, &segs) != nil {
		return nil
	}
	by := map[string][][2]float64{}
	for _, s := range segs {
		if s.Speaker == "" || s.End-s.Start < voiceSpanMin {
			continue
		}
		by[s.Speaker] = append(by[s.Speaker], [2]float64{s.Start + voiceSpanTrim, s.End - voiceSpanTrim})
	}
	out := map[string][][2]float64{}
	for sp, xs := range by {
		sort.SliceStable(xs, func(i, j int) bool { return xs[i][1]-xs[i][0] > xs[j][1]-xs[j][0] })
		total := 0.0
		for _, x := range xs {
			if total >= voiceSpanTotal {
				break
			}
			if d := x[1] - x[0]; total+d > voiceSpanTotal {
				x[1] = x[0] + voiceSpanTotal - total
			}
			out[sp] = append(out[sp], x)
			total += x[1] - x[0]
		}
		sort.Slice(out[sp], func(i, j int) bool { return out[sp][i][0] < out[sp][j][0] })
	}
	return out
}

// errNoVoiceModel: Parakeet runs without the speaker model (an older
// deploy/parakeet, or the model file is missing).
var errNoVoiceModel = errors.New("ai: Parakeet has no speaker model")

// voiceFile posts an episode and the speech to use to Parakeet's
// /audio/speakers and returns a voice summary per speaker.
func voiceFile(ctx context.Context, hc *http.Client, baseURL, key, path string, spans map[string][][2]float64) ([]store.EpisodeVoice, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sj, _ := json.Marshal(spans)
	var head bytes.Buffer
	mw := multipart.NewWriter(&head)
	mw.WriteField("spans", string(sj))
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+filepath.Base(path)+`"`)
	h.Set("Content-Type", "application/octet-stream")
	if _, err := mw.CreatePart(h); err != nil {
		return nil, err
	}
	tail := "\r\n--" + mw.Boundary() + "--\r\n"
	body := io.MultiReader(bytes.NewReader(head.Bytes()), f, strings.NewReader(tail))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/audio/speakers", body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(head.Len()) + st.Size() + int64(len(tail))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, transportErr(ctx, fmt.Errorf("voices request: %w", err))
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, transportErr(ctx, fmt.Errorf("voices reply: %w", err))
	}
	switch {
	case res.StatusCode == http.StatusNotImplemented, res.StatusCode == http.StatusNotFound:
		return nil, errNoVoiceModel
	case unreachableStatus(res.StatusCode):
		return nil, errUnreachable{err: fmt.Errorf("voices: HTTP %d", res.StatusCode), status: res.StatusCode}
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("ai: voices: HTTP %d: %s", res.StatusCode, bytes.TrimSpace(b[:min(len(b), 300)]))
	}
	var v struct {
		Model    string `json:"model"`
		Speakers map[string]struct {
			Embedding []float32 `json:"embedding"`
			Seconds   float64   `json:"seconds"`
		} `json:"speakers"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("ai: voices reply: %w", err)
	}
	if v.Model == "" {
		return nil, errors.New("ai: voices reply names no model")
	}
	out := make([]store.EpisodeVoice, 0, len(v.Speakers))
	for sp, x := range v.Speakers {
		if _, ok := spans[sp]; !ok || len(x.Embedding) == 0 {
			continue
		}
		out = append(out, store.EpisodeVoice{Speaker: sp, Model: v.Model, Embedding: x.Embedding, Seconds: x.Seconds})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Speaker < out[j].Speaker })
	return out, nil
}

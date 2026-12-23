// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"phon/internal/jobs"
	"phon/internal/render"
	"phon/internal/store"
	"phon/internal/wire"
	"phon/internal/wordspans"
)

// JobAnalysis measures an episode's original (docs/ARCHITECTURE.md):
// loudness and the silence map, for clients that apply audio settings
// themselves. It runs for every stored copy, and takes seconds.
const JobAnalysis = "analysis"

type analysisJob struct {
	Episode int64 `json:"episode"`
	User    int64 `json:"user"` // who it is for; 0 = nobody in particular
}

// DeviceEffects says the client applies audio settings itself and wants
// the original plus its analysis, not a render: the header
// Phon-Effects: device, its alias X-Phon-Client: native (the native
// app's name for it), or ?effects=device on an audio URL.
func DeviceEffects(r *http.Request) bool {
	return wire.Get(r.Header, wire.Effects) == "device" || strings.EqualFold(wire.Get(r.Header, wire.Client), "native") ||
		r.URL.Query().Get("effects") == "device"
}

// analysisFor returns the stored analysis when it measured the current copy
// and its measurements are still right (it may predate peaks).
func (m *Manager) analysisFor(episodeID int64) (store.Analysis, store.Asset, bool) {
	asset, err := m.Store.Asset(episodeID)
	if err != nil {
		return store.Analysis{}, asset, false
	}
	a, err := m.Store.EpisodeAnalysis(episodeID)
	return a, asset, err == nil && a.AssetSHA256 == asset.SHA256 && a.Version >= render.OriginalUsable
}

// analysisDone: nothing more to do for this episode's analysis. An older
// usable one is refreshed only while the original is still on disk.
func (m *Manager) analysisDone(episodeID int64) bool {
	a, asset, ok := m.analysisFor(episodeID)
	if !ok {
		return false
	}
	if a.Version >= render.OriginalVersion {
		return true
	}
	_, err := os.Stat(asset.Path)
	return err != nil
}

// QueueAnalysis queues the analysis of an episode's original (and its
// download, if the server has no copy yet), unless it is done already.
func (m *Manager) QueueAnalysis(userID, episodeID int64, prio int) error {
	if m.Jobs == nil {
		return nil
	}
	if m.analysisDone(episodeID) {
		return nil
	}
	// Clients ask on every status call: one that failed for good in the
	// last day (a dead enclosure, say) is not fetched again each time.
	if m.Store.RecentlyFinished(fmt.Sprintf("analysis:%d", episodeID), time.Now().Add(-24*time.Hour), time.Now().Add(-10*time.Minute)) {
		return nil
	}
	return m.Jobs.Enqueue(JobAnalysis, analysisJob{Episode: episodeID, User: userID},
		store.JobOptions{Dedupe: fmt.Sprintf("analysis:%d", episodeID), Priority: prio, MaxAttempts: 4})
}

func (m *Manager) runAnalysis(ctx context.Context, payload json.RawMessage) error {
	var j analysisJob
	if err := json.Unmarshal(payload, &j); err != nil {
		return jobs.Permanent(err)
	}
	if m.analysisDone(j.Episode) {
		return nil
	}
	t0 := time.Now()
	var oa *render.OriginalAnalysis
	asset, err := m.Store.Asset(j.Episode)
	if _, statErr := os.Stat(asset.Path); err != nil || statErr != nil {
		if err := m.checkStorage(j.User); err != nil {
			return err
		}
		if asset, oa, err = m.downloadAnalysing(ctx, j.Episode); err != nil {
			return err
		}
		m.ready(j.User, j.Episode, "original", "")
	}
	if _, err := m.ReadEmbeddedChapters(ctx, j.Episode, asset.Path); err != nil {
		m.Log.Warn("embedded chapters", "episode", j.Episode, "err", err)
	}
	if oa == nil {
		t0 = time.Now()
		if oa, err = m.Renderer.AnalyzeOriginal(ctx, asset.Path); err != nil {
			return fmt.Errorf("analyze: %w", err)
		}
	}
	data, _ := json.Marshal(oa)
	if err := m.Store.PutAnalysis(store.Analysis{EpisodeID: j.Episode, Version: render.OriginalVersion,
		AssetSHA256: asset.SHA256, Duration: oa.Duration, Data: data}); err != nil {
		return err
	}
	m.Log.Info("audio analysed", "episode", j.Episode, "seconds", int(oa.Duration), "silences", len(oa.Silences),
		"lufs", oa.Loudness.I, "took", time.Since(t0).Round(100*time.Millisecond))
	m.ready(j.User, j.Episode, "analysis", "")
	// The original is stored and analysed: the standard rendition follows,
	// for whoever plays it on the web with sound processing on.
	m.renderAfterDownload(j.Episode)
	return nil
}

// downloadAnalysing fetches the episode (joining a fetch in progress) and
// analyses the copy while it arrives, so the analysis is ready when the
// download ends. The analysis is nil when it could not run on the stream
// (a format that needs to seek, or a copy already complete): the caller
// analyses the file.
func (m *Manager) downloadAnalysing(ctx context.Context, episodeID int64) (store.Asset, *render.OriginalAnalysis, error) {
	f, err := m.fillFor(episodeID)
	if err != nil {
		return store.Asset{EpisodeID: episodeID}, nil, err
	}
	var oa *render.OriginalAnalysis
	var aerr error
	analysed := make(chan struct{})
	if _, _, done, _, _ := f.state(); !done && f.streamable() {
		rd, err := f.reader(ctx)
		if err == nil {
			go func() {
				defer close(analysed)
				defer rd.Close()
				oa, aerr = m.Renderer.AnalyzeOriginalStream(ctx, rd)
			}()
		} else {
			close(analysed)
		}
	} else {
		close(analysed)
	}
	asset, err := f.wait(ctx)
	<-analysed
	if err != nil {
		return asset, nil, err
	}
	if aerr != nil {
		m.Log.Info("analysis while fetching failed; analysing the file", "episode", episodeID, "err", aerr)
		oa = nil
	}
	return asset, oa, nil
}

// checkStorage refuses a download the user's storage cap does not allow.
func (m *Manager) checkStorage(userID int64) error {
	if userID == 0 {
		return nil
	}
	limit, _, err := m.Store.UserLimits(userID)
	if err != nil {
		return err
	}
	if used, _ := m.Store.UserAudioBytes(userID); limit > 0 && used >= limit {
		return jobs.Permanent(ErrStorageLimit)
	}
	return nil
}

// Analysis is the measured part of the episode analysis document
// (native app request 35); the API adds the links to everything else known
// about the episode.
type Analysis struct {
	// The original this analysis describes: download it with ?download=1
	// (and Phon-Effects: device) and check its ETag.
	ETag        string `json:"etag"`
	Bytes       int64  `json:"bytes"`
	ContentType string `json:"content_type,omitempty"`
	*render.OriginalAnalysis
	At int64 `json:"analysed_at"`
	// WordSpans are the wake words and swear words in the word-timed
	// transcript (with the user's own words), padded 80 ms either side;
	// [] until there is one.
	WordSpans []wordspans.Span `json:"word_spans"`
}

// AnalysisOf returns an episode's analysis, or nil while it is not ready;
// then it is queued at play priority. An analysis from before peaks is
// served with peaks [] and refreshed: at play priority when the episode is
// being played (its waveform shows within seconds), else at backlog.
func (m *Manager) AnalysisOf(userID, episodeID int64, playing bool) (*Analysis, error) {
	a, asset, ok := m.analysisFor(episodeID)
	if !ok {
		return nil, m.QueueAnalysis(userID, episodeID, PrioPlay)
	}
	var oa render.OriginalAnalysis
	if err := json.Unmarshal(a.Data, &oa); err != nil {
		return nil, errors.New("stored analysis is unreadable")
	}
	if oa.Peaks == nil {
		// Analysed before peaks existed: [] for now, filled in by a cheap
		// refresh while the server still has the original.
		oa.Peaks = []float64{}
		prio := PrioBacklog
		if playing {
			prio = PrioPlay
		}
		m.QueueAnalysis(userID, episodeID, prio)
	}
	return &Analysis{ETag: assetETag(asset), Bytes: asset.Bytes, ContentType: asset.ContentType, OriginalAnalysis: &oa, At: a.CreatedAt,
		WordSpans: m.WordSpans(userID, episodeID)}, nil
}

// originalAnalysis is the analysis /analysis publishes for the episode,
// analysing the original first when that has not happened yet. Renders take
// from it the silences they trim (the app cuts those), the hum to notch and
// the loudness their gain is predicted from.
func (m *Manager) originalAnalysis(ctx context.Context, episodeID int64, asset store.Asset) (*render.OriginalAnalysis, error) {
	a, _, ok := m.analysisFor(episodeID)
	if !ok {
		oa, err := m.Renderer.AnalyzeOriginal(ctx, asset.Path)
		if err != nil {
			return nil, err
		}
		data, _ := json.Marshal(oa)
		if err := m.Store.PutAnalysis(store.Analysis{EpisodeID: episodeID, Version: render.OriginalVersion,
			AssetSHA256: asset.SHA256, Duration: oa.Duration, Data: data}); err != nil {
			return nil, err
		}
		return oa, nil
	}
	var oa render.OriginalAnalysis
	if err := json.Unmarshal(a.Data, &oa); err != nil {
		return nil, err
	}
	return &oa, nil
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package dai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"phon/internal/ua"
	"time"

	"phon/internal/jobs"
	"phon/internal/store"
)

// JobDAI is the detection job for one episode, run once its copy exists.
const JobDAI = "dai"

// Priority: after a new episode's render (80), ahead of backlog renders.
const Priority = 75

const (
	maxPrintSeconds = 180 // longer spans are not kept as recurring prints
	maxSecondBytes  = 2 << 30
)

// Manager runs detection.
type Manager struct {
	Store  *store.Store
	Jobs   *jobs.Runner
	Client *http.Client // must refuse non-public addresses (safehttp)
	TmpDir string
	FFmpeg string
	Log    *slog.Logger
	// Changed tells users their data changed (new detected chapters).
	Changed func(users ...int64)
}

type job struct {
	Episode int64 `json:"episode"`
}

// Register installs the job handler.
func (m *Manager) Register() {
	m.Jobs.Handle(JobDAI, 1, 30*time.Minute, m.run)
}

// Queue asks for detection on an episode whose copy has just been stored.
func (m *Manager) Queue(episodeID int64) {
	err := m.Jobs.Enqueue(JobDAI, job{Episode: episodeID}, store.JobOptions{Dedupe: fmt.Sprintf("dai:%d", episodeID), Priority: Priority, MaxAttempts: 3})
	if err != nil && m.Log != nil {
		m.Log.Error("dai: queue", "episode", episodeID, "err", err)
	}
}

// Backfill queues detection, at low priority, for copies stored before
// detection existed (or re-downloaded since).
func (m *Manager) Backfill() {
	ids, err := m.Store.UncheckedAssets(50)
	if err != nil {
		return
	}
	for _, id := range ids {
		m.Jobs.Enqueue(JobDAI, job{Episode: id}, store.JobOptions{Dedupe: fmt.Sprintf("dai:%d", id), Priority: 5, MaxAttempts: 3})
	}
}

// found is an inserted span, with the library print it matched, if any.
type found struct {
	Span
	print int64
	conf  float64
}

func (m *Manager) run(ctx context.Context, payload json.RawMessage) error {
	var j job
	if err := json.Unmarshal(payload, &j); err != nil {
		return jobs.Permanent(err)
	}
	asset, err := m.Store.Asset(j.Episode)
	if err != nil {
		return nil // no copy (yet): queued again when there is one
	}
	if r, err := m.Store.DAIResultFor(j.Episode); err == nil && r.AssetSHA == asset.SHA256 && r.Method != "skipped" {
		return nil // this copy was checked
	}
	src, err := m.Store.EpisodeAudio(j.Episode)
	if err != nil {
		return jobs.Permanent(err)
	}
	log := m.Log.With("episode", j.Episode)
	start := time.Now()
	a, err := Fingerprint(ctx, m.FFmpeg, asset.Path)
	if err != nil {
		return err
	}

	// 1. The show's recurring ads: found at once, even when both fetches carry them.
	var spans []found
	prints, err := m.Store.AdPrints(src.ShowID)
	if err != nil {
		return err
	}
	if len(prints) > 0 {
		idx := Index(a)
		for _, p := range prints {
			if s, ok := Find(a, idx, PrintFrom(p.Data)); ok {
				spans = append(spans, found{s, p.ID, 0.95})
				m.Store.SawAdPrint(p.ID)
			}
		}
		if len(spans) > 0 {
			m.write(j.Episode, spans) // before the second fetch, so a listener can skip them now
		}
	}

	// 2. A second fetch: spans of Phon's copy it lacks are inserted.
	method := "library"
	if m.Store.ShowLooksStatic(src.ShowID) {
		method = "skipped"
	} else if src.URL != "" {
		path, sum, err := m.fetch(ctx, j.Episode, src)
		if err != nil {
			log.Info("dai: second fetch failed", "host", src.Host, "err", err.Error())
			if len(spans) == 0 {
				return err // retried later
			}
		} else {
			defer os.Remove(path)
			if sum == asset.SHA256 {
				method = "identical"
			} else if b, err := Fingerprint(ctx, m.FFmpeg, path); err != nil {
				log.Info("dai: second copy unreadable", "err", err.Error())
			} else if diff := Inserted(a, b); diff == nil {
				method = "unrelated"
			} else {
				method = "diff"
				for _, s := range diff {
					if covered(s, spans) {
						continue
					}
					f := found{s, 0, 0.9}
					// New to the library: recognised from the first second next time.
					if s.Len() <= maxPrintSeconds {
						if pr := Slice(a, s); len(pr) > 0 {
							if id, err := m.Store.AddAdPrint(src.ShowID, s.Len(), pr.Bytes()); err == nil {
								f.print = id
							}
						}
					}
					spans = append(spans, f)
				}
			}
		}
	}
	changed := m.write(j.Episode, spans)
	out := make([]store.DAISpan, len(spans))
	total := 0.0
	for i, s := range spans {
		out[i] = store.DAISpan{Start: s.Start, End: s.End}
		total += s.Len()
	}
	if err := m.Store.PutDAIResult(store.DAIResult{EpisodeID: j.Episode, ShowID: src.ShowID, AssetSHA: asset.SHA256, Method: method, Spans: out}); err != nil {
		return err
	}
	log.Info("dai: checked", "method", method, "ads", len(spans), "ad_seconds", int(total), "changed", changed, "took_s", int(time.Since(start).Seconds()))
	return nil
}

// covered reports whether most of s is already in one of the spans.
func covered(s Span, spans []found) bool {
	for _, f := range spans {
		ov := math.Min(s.End, f.End) - math.Max(s.Start, f.Start)
		if ov > 0.5*s.Len() {
			return true
		}
	}
	return false
}

// write stores the spans as detected ad chapters when they differ from what
// is stored (so choices on unchanged chapters survive), and tells listeners.
func (m *Manager) write(episodeID int64, spans []found) bool {
	var next []store.NewChapter
	for _, s := range spans {
		next = append(next, store.NewChapter{Kind: "ad", Title: "Inserted ad", Start: round(s.Start), End: round(s.End), FingerprintID: s.print, Confidence: s.conf})
	}
	sortChapters(next)
	have, err := m.Store.DetectedChapters(episodeID, "ad")
	if err == nil && same(have, next) {
		return false
	}
	if err := m.Store.ReplaceDetected(episodeID, "ad", next); err != nil {
		m.Log.Error("dai: store chapters", "episode", episodeID, "err", err)
		return false
	}
	if m.Changed != nil {
		if users, err := m.Store.EpisodeListeners(episodeID); err == nil && len(users) > 0 {
			m.Changed(users...)
		}
	}
	return true
}

func round(t float64) float64 { return math.Round(t*10) / 10 }

func sortChapters(c []store.NewChapter) {
	for i := 1; i < len(c); i++ {
		for k := i; k > 0 && c[k].Start < c[k-1].Start; k-- {
			c[k], c[k-1] = c[k-1], c[k]
		}
	}
}

func same(a, b []store.NewChapter) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Abs(a[i].Start-b[i].Start) > 0.5 || math.Abs(a[i].End-b[i].End) > 0.5 || a[i].FingerprintID != b[i].FingerprintID {
			return false
		}
	}
	return true
}

// fetch downloads the enclosure a second time to a temporary file. Never
// served to anyone: it only shows which audio differs between fetches.
func (m *Manager) fetch(ctx context.Context, episodeID int64, src store.EpisodeAudio) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
	if err != nil {
		return "", "", jobs.Permanent(errors.New("bad enclosure address"))
	}
	req.Header.Set("User-Agent", ua.String())
	res, err := m.Client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("from %s: %s", src.Host, kind(err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("from %s: status %d", src.Host, res.StatusCode)
	}
	f, err := os.CreateTemp(m.TmpDir, fmt.Sprintf("dai-%d-", episodeID))
	if err != nil {
		return "", "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(res.Body, maxSecondBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxSecondBytes {
		err = errors.New("too large")
	}
	if err != nil {
		os.Remove(f.Name())
		return "", "", fmt.Errorf("from %s: %s", src.Host, kind(err))
	}
	return f.Name(), hex.EncodeToString(h.Sum(nil)), nil
}

// kind describes a network error without its URL (it may hold a feed token).
func kind(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	}
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) {
		if inner := ue.Unwrap(); inner != nil {
			return inner.Error()
		}
	}
	return "network error"
}

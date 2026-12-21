// SPDX-License-Identifier: AGPL-3.0-or-later

// Package details fills in what an episode's info page shows beyond the feed
// item itself: chapters (the publisher's file, psc chapters or timestamps in
// the show notes), the publisher's transcript, and the fediverse comment
// thread.
//
// Every address it fetches comes from a feed and may hold a member's token,
// so errors and logs name the host only, never the URL.
package details

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"phon/internal/ua"
	"strconv"
	"strings"
	"sync"
	"time"

	"phon/internal/feed"
	"phon/internal/jobs"
	"phon/internal/store"
)

const (
	JobChapters   = "chapters"
	JobTranscript = "transcript"

	maxChapterBytes    = 2 << 20
	maxTranscriptBytes = 8 << 20
	maxCommentBytes    = 4 << 20

	// recheck is how long an episode that had nothing (or whose job is still
	// queued or failed) is left alone before Ensure looks again.
	recheck = 24 * time.Hour
)

// Manager fetches and stores episode details.
type Manager struct {
	Store  *store.Store
	Jobs   *jobs.Runner
	Client *http.Client // must refuse non-public addresses (safehttp)
	Log    *slog.Logger

	mu       sync.Mutex
	comments map[int64]cachedComments
}

type job struct {
	Episode int64 `json:"episode"`
}

// Register installs the job handlers.
func (m *Manager) Register() {
	m.Jobs.Handle(JobChapters, 2, 2*time.Minute, m.runChapters)
	m.Jobs.Handle(JobTranscript, 2, 3*time.Minute, m.runTranscript)
}

// Ensure queues the chapter and transcript jobs for an episode unless they
// have been done already. It is cheap and safe to call on every view: an
// episode is looked at again only when the feed changed what it points to,
// or a day after a run that found nothing or failed.
func (m *Manager) Ensure(episodeID int64) { m.EnsureAt(episodeID, PrioDefault) }

// Priorities for chapter and transcript jobs (the job queue runs higher first).
const (
	PrioDefault = 50
	PrioNew     = 70 // a new episode: ready before the listener opens the app
)

// EnsureAt is Ensure at a priority; a job already queued is raised, never lowered.
func (m *Manager) EnsureAt(episodeID int64, prio int) {
	d, err := m.Store.EpisodeDetailSource(episodeID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			m.Log.Error("details: read episode", "episode", episodeID, "err", err)
		}
		return
	}
	it := parseMeta(d.Meta)
	for _, k := range []struct{ name, sig string }{
		{JobChapters, chaptersSig(it, d)},
		{JobTranscript, transcriptSig(it, d)},
	} {
		if !m.due(k.name, episodeID, k.sig) {
			if prio > PrioDefault { // queued earlier at a lower priority: raise it
				m.Jobs.Enqueue(k.name, job{Episode: episodeID}, store.JobOptions{Dedupe: fmt.Sprintf("%s:%d", k.name, episodeID), Priority: prio, MaxAttempts: 4, RaiseOnly: true})
			}
			continue
		}
		err := m.Jobs.Enqueue(k.name, job{Episode: episodeID}, store.JobOptions{
			Dedupe: fmt.Sprintf("%s:%d", k.name, episodeID), Priority: prio, MaxAttempts: 4})
		if err != nil {
			m.Log.Error("details: queue", "kind", k.name, "episode", episodeID, "err", err)
			continue
		}
		m.mark(k.name, episodeID, k.sig, "queued")
	}
}

// The marker for a job and episode lives in the kv table as
// "<signature>:<outcome>:<unix ms>". The signature is a hash of the inputs
// (never the URLs themselves), so a feed update that changes them makes the
// episode due again at once. Outcomes: found, none, queued, failed.
func markerKey(kind string, episodeID int64) string {
	return "details:" + kind + ":" + strconv.FormatInt(episodeID, 10)
}

func (m *Manager) due(kind string, episodeID int64, sig string) bool {
	v, err := m.Store.GetKV(markerKey(kind, episodeID))
	if err != nil || v == "" {
		return true
	}
	parts := strings.Split(v, ":")
	if len(parts) != 3 || parts[0] != sig {
		return true
	}
	if parts[1] == "found" {
		return false
	}
	at, _ := strconv.ParseInt(parts[2], 10, 64)
	return m.Store.Now().Sub(time.UnixMilli(at)) >= recheck
}

func (m *Manager) mark(kind string, episodeID int64, sig, outcome string) {
	v := sig + ":" + outcome + ":" + strconv.FormatInt(m.Store.Now().UnixMilli(), 10)
	if err := m.Store.SetKV(markerKey(kind, episodeID), v); err != nil {
		m.Log.Error("details: mark", "kind", kind, "episode", episodeID, "err", err)
	}
}

func parseMeta(meta []byte) feed.Item {
	var it feed.Item
	if len(meta) > 0 {
		_ = json.Unmarshal(meta, &it) // unreadable metadata is the same as none
	}
	return it
}

func sig(parts ...any) string {
	b, _ := json.Marshal(parts)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// load reads the episode for a job handler.
func (m *Manager) load(payload json.RawMessage) (int64, store.EpisodeDetail, feed.Item, error) {
	var j job
	if err := json.Unmarshal(payload, &j); err != nil {
		return 0, store.EpisodeDetail{}, feed.Item{}, jobs.Permanent(err)
	}
	d, err := m.Store.EpisodeDetailSource(j.Episode)
	if errors.Is(err, store.ErrNotFound) {
		return j.Episode, d, feed.Item{}, jobs.Permanent(errors.New("episode is gone"))
	}
	if err != nil {
		return j.Episode, d, feed.Item{}, err
	}
	return j.Episode, d, parseMeta(d.Meta), nil
}

// fetchError is a failed fetch, described without the URL.
type fetchError struct {
	msg       string
	permanent bool // asking again will not help
}

func (e *fetchError) Error() string { return e.msg }

func isPermanent(err error) bool {
	var fe *fetchError
	return errors.As(err, &fe) && fe.permanent
}

// jobErr wraps a permanent fetch error for the job runner.
// hostOf is the only part of an address that may be logged.
func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return "unknown host"
	}
	return u.Hostname()
}

// fetch gets up to limit bytes from an http(s) address. what names the thing
// fetched in errors ("chapters", "transcript", "comments"). It returns the
// body and the response Content-Type.
func (m *Manager) fetch(ctx context.Context, what, raw string, limit int64, accept string) ([]byte, string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, "", &fetchError{what + ": bad address", true}
	}
	host := u.Hostname()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", &fetchError{what + ": bad address", true}
	}
	req.Header.Set("User-Agent", ua.String())
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	res, err := m.Client.Do(req)
	if err != nil {
		return nil, "", &fetchError{fmt.Sprintf("%s from %s failed: %s", what, host, errKind(err)), false}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		// Gone, forbidden and other client errors will not get better; a
		// timeout or rate limit may.
		perm := res.StatusCode/100 == 4 && res.StatusCode != http.StatusRequestTimeout &&
			res.StatusCode != http.StatusTooEarly && res.StatusCode != http.StatusTooManyRequests
		return nil, "", &fetchError{fmt.Sprintf("%s from %s: status %d", what, host, res.StatusCode), perm}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, "", &fetchError{fmt.Sprintf("%s from %s interrupted: %s", what, host, errKind(err)), false}
	}
	if int64(len(data)) > limit {
		return nil, "", &fetchError{fmt.Sprintf("%s from %s is too large", what, host), true}
	}
	return data, res.Header.Get("Content-Type"), nil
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
	if strings.Contains(msg, "://") || strings.Contains(msg, "?") {
		return "network error"
	}
	return msg
}

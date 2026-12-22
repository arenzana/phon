// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
)

// Job is a unit of background work.
type Job struct {
	ID          int64
	Kind        string
	Payload     json.RawMessage
	Attempts    int
	MaxAttempts int
	CreatedAt   time.Time
}

// JobOptions tune an enqueue.
type JobOptions struct {
	Dedupe      string    // at most one unfinished job with this value; "" = no deduplication
	Priority    int       // higher runs first
	RunAfter    time.Time // zero = now
	MaxAttempts int       // zero = 5
	RaiseOnly   bool      // with Dedupe: only raise the priority of an unfinished job; never add one
}

// Enqueue adds a job. With Dedupe set and a queued job of the same value
// already present, nothing is added, but a higher priority is passed on to the
// existing job (an episode just queued by a user outranks background work).
// While one runs, a single follow-up is queued (with that request's payload) and
// runs after it: what changed during the run is not lost. Asked for again,
// the follow-up is coalesced like any queued job.
func (s *Store) Enqueue(kind string, payload any, o JobOptions) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if o.MaxAttempts == 0 {
		o.MaxAttempts = 5
	}
	var dedupe any
	if o.Dedupe != "" {
		dedupe = o.Dedupe
	}
	run := int64(0)
	if !o.RunAfter.IsZero() {
		run = o.RunAfter.UnixMilli()
	}
	return s.tx(func(tx *sql.Tx) error {
		if o.Dedupe != "" {
			res, err := tx.Exec(`UPDATE jobs SET priority = max(priority, ?), run_after = CASE WHEN ? > priority THEN min(run_after, ?) ELSE run_after END
				WHERE dedupe = ? AND status = 'queued'`, o.Priority, o.Priority, run, o.Dedupe)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				return nil
			}
			if o.RaiseOnly {
				_, err := tx.Exec(`UPDATE jobs SET priority = max(priority, ?) WHERE dedupe = ? AND status = 'running'`, o.Priority, o.Dedupe)
				return err
			}
		}
		_, err := tx.Exec(`INSERT INTO jobs (kind, payload, dedupe, priority, max_attempts, run_after, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			kind, string(b), dedupe, o.Priority, o.MaxAttempts, run, s.now())
		return err
	})
}

// Claim takes the best ready job of one of the given kinds, or returns nil.
func (s *Store) Claim(kinds []string) (*Job, error) {
	return s.ClaimAt(kinds, math.MinInt64)
}

// ClaimAt is Claim limited to jobs whose priority is at least minPriority
// (a worker kept for urgent work: jobs.Runner.Reserve).
func (s *Store) ClaimAt(kinds []string, minPriority int64) (*Job, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	args := []any{s.now()}
	for _, k := range kinds {
		args = append(args, k)
	}
	now := s.now()
	args = append(args, now, minPriority)
	var j Job
	var payload string
	var created int64
	err := s.db.QueryRow(`UPDATE jobs SET status = 'running', attempts = attempts + 1, locked_at = ?
		WHERE id = (SELECT id FROM jobs q WHERE status = 'queued' AND kind IN (?`+strings.Repeat(", ?", len(kinds)-1)+`) AND run_after <= ? AND priority >= ?
			AND (q.dedupe IS NULL OR NOT EXISTS (SELECT 1 FROM jobs r WHERE r.dedupe = q.dedupe AND r.status = 'running'))
			ORDER BY priority DESC, run_after, id LIMIT 1)
		RETURNING id, kind, payload, attempts, max_attempts, created_at`, args...).Scan(&j.ID, &j.Kind, &payload, &j.Attempts, &j.MaxAttempts, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j.Payload = json.RawMessage(payload)
	j.CreatedAt = time.UnixMilli(created)
	return &j, nil
}

// Done marks a job finished.
func (s *Store) Done(id int64) error {
	_, err := s.db.Exec(`UPDATE jobs SET status = 'done', finished_at = ?, last_error = '' WHERE id = ?`, s.now(), id)
	return err
}

// Fail records a failed attempt. The job is retried at retryAt unless it has
// used all its attempts, in which case it is marked failed.
// A queued follow-up of the same job takes the place of the retry.
func (s *Store) Fail(id int64, msg string, retryAt time.Time) error {
	_, err := s.db.Exec(`UPDATE jobs SET last_error = ?,
		status = CASE WHEN attempts >= max_attempts OR `+followupQueued+` THEN 'failed' ELSE 'queued' END,
		finished_at = CASE WHEN attempts >= max_attempts OR `+followupQueued+` THEN ? ELSE 0 END,
		run_after = ? WHERE id = ?`, msg, s.now(), retryAt.UnixMilli(), id)
	return err
}

// Defer returns a running job to the queue to run at runAt without counting
// the attempt it just made (jobs.Later: a service it needs is unreachable).
// A queued follow-up of the same job takes its place instead.
func (s *Store) Defer(id int64, msg string, runAt time.Time) error {
	return s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM jobs WHERE id = ? AND `+followupQueued, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return nil
		}
		_, err = tx.Exec(`UPDATE jobs SET status = 'queued', attempts = max(attempts - 1, 0), last_error = ?, finished_at = 0, run_after = ?
			WHERE id = ?`, msg, runAt.UnixMilli(), id)
		return err
	})
}

// RunDeferredNow makes queued jobs of a kind that were put back with an
// error starting with prefix (Defer) ready to run now: the service they
// waited for is back.
func (s *Store) RunDeferredNow(kinds []string, prefix string) (int64, error) {
	if len(kinds) == 0 {
		return 0, nil
	}
	args := []any{s.now()}
	for _, k := range kinds {
		args = append(args, k)
	}
	args = append(args, prefix+"%", s.now())
	res, err := s.db.Exec(`UPDATE jobs SET run_after = ? WHERE status = 'queued' AND kind IN (?`+strings.Repeat(", ?", len(kinds)-1)+`)
		AND last_error LIKE ? AND run_after > ?`, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// followupQueued: in an UPDATE of jobs, a queued job with the same dedupe
// value exists (a follow-up asked for while this one ran).
const followupQueued = `(dedupe IS NOT NULL AND EXISTS (SELECT 1 FROM jobs f WHERE f.dedupe = jobs.dedupe AND f.status = 'queued' AND f.id <> jobs.id))`

// FailPermanently marks a job failed without further retries.
func (s *Store) FailPermanently(id int64, msg string) error {
	_, err := s.db.Exec(`UPDATE jobs SET status = 'failed', last_error = ?, finished_at = ? WHERE id = ?`, msg, s.now(), id)
	return err
}

// RequeueStale returns jobs that were running when the server stopped (locked
// before the given time) to the queue. Call at start-up.
func (s *Store) RequeueStale(lockedBefore time.Time) (int64, error) {
	// A job that used its last attempt when the server stopped (perhaps by
	// crashing it) fails instead of running again on every start.
	// One with a queued follow-up gives way to it.
	res, err := s.db.Exec(`UPDATE jobs SET
		status = CASE WHEN attempts >= max_attempts OR `+followupQueued+` THEN 'failed' ELSE 'queued' END,
		finished_at = CASE WHEN attempts >= max_attempts OR `+followupQueued+` THEN ? ELSE 0 END,
		last_error = CASE WHEN attempts >= max_attempts THEN 'interrupted: the server stopped during the last attempt'
			WHEN `+followupQueued+` THEN 'interrupted: a newer run is queued' ELSE last_error END
		WHERE status = 'running' AND locked_at < ?`, s.now(), lockedBefore.UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// PruneJobs deletes finished jobs older than the given time.
func (s *Store) PruneJobs(before time.Time) error {
	_, err := s.db.Exec(`DELETE FROM jobs WHERE status IN ('done', 'failed') AND finished_at < ?`, before.UnixMilli())
	return err
}

// RecentFailure returns the error of the latest job with this dedupe value
// when it failed for good after `since` and nothing newer is queued, running
// or done. ok is false otherwise.
func (s *Store) RecentFailure(dedupe string, since time.Time) (lastError string, ok bool) {
	var status string
	err := s.db.QueryRow(`SELECT status, coalesce(last_error, '') FROM jobs WHERE dedupe = ?
		ORDER BY id DESC LIMIT 1`, dedupe).Scan(&status, &lastError)
	if err != nil || status != "failed" {
		return "", false
	}
	var finished int64
	s.db.QueryRow(`SELECT coalesce(finished_at, 0) FROM jobs WHERE dedupe = ? ORDER BY id DESC LIMIT 1`, dedupe).Scan(&finished)
	if finished < since.UnixMilli() {
		return "", false
	}
	return lastError, true
}

// PendingSteps lists the preparation steps of an episode still queued or
// running, in the order a player shows them: analysis, transcript (also a
// device's open job), speakers, chapters, ads. "download" is the media
// manager's to add.
func (s *Store) PendingSteps(episodeID int64) []string {
	step := map[string]string{"analysis": "analysis", "ai.transcribe": "transcript", "ai.speakers": "speakers",
		"ai.chapters": "chapters", "ai.sponsors": "ads", "dai": "ads"}
	have := map[string]bool{}
	// A job parked far ahead (AI paused until the spend limit resets) is not
	// "in a minute": leave it out.
	rows, err := s.db.Query(`SELECT DISTINCT kind FROM jobs WHERE status IN ('queued', 'running') AND json_extract(payload, '$.episode') = ?
		AND run_after < ?`, episodeID, s.now()+15*60*1000)
	if err == nil {
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && step[k] != "" {
				have[step[k]] = true
			}
		}
		rows.Close()
	}
	var open int
	s.db.QueryRow(`SELECT count(*) FROM edge_jobs WHERE episode_id = ? AND status = 'open'`, episodeID).Scan(&open)
	if open > 0 {
		have["transcript"] = true
	}
	out := []string{}
	for _, k := range []string{"analysis", "transcript", "speakers", "chapters", "ads"} {
		if have[k] {
			out = append(out, k)
		}
	}
	return out
}

// OpenJob reports whether a job of this kind for the episode is queued or
// running.
func (s *Store) OpenJob(kind string, episodeID int64) bool {
	var n int
	s.db.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND status IN ('queued', 'running') AND json_extract(payload, '$.episode') = ?`,
		kind, episodeID).Scan(&n)
	return n > 0
}

// RecentlyFinished reports whether the newest job with this dedupe value
// failed since failedSince or finished well since doneSince. Callers that
// re-queue on every client poll use it so a finished job is not run again
// at once (a failure would otherwise retry without end).
func (s *Store) RecentlyFinished(dedupe string, failedSince, doneSince time.Time) bool {
	var status string
	var finished int64
	err := s.db.QueryRow(`SELECT status, coalesce(finished_at, 0) FROM jobs WHERE dedupe = ? ORDER BY id DESC LIMIT 1`, dedupe).Scan(&status, &finished)
	if err != nil {
		return false
	}
	switch status {
	case "failed":
		return finished >= failedSince.UnixMilli()
	case "done":
		return finished >= doneSince.UnixMilli()
	}
	return false
}

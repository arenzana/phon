// SPDX-License-Identifier: AGPL-3.0-or-later

// Package jobs runs background work from the store's job queue: a fixed
// number of workers per kind of job, retries with backoff, and recovery of
// jobs that were running when the server stopped.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"runtime/debug"
	"sync"
	"time"

	"phon/internal/store"
)

// Handler does one job. Returning an error retries it later (until its
// attempts run out); wrapping the error with Permanent fails it at once.
type Handler func(ctx context.Context, payload json.RawMessage) error

type permanent struct{ error }

// Permanent marks an error that retrying cannot fix.
func Permanent(err error) error { return permanent{err} }

type later struct {
	error
	after time.Duration
}

func (l later) Unwrap() error { return l.error }

// Later puts the job back in the queue to run again after d without using up
// an attempt: the job could not start for a reason outside it (a service it
// needs is unreachable). The caller chooses the wait. A job still waiting
// MaxWait after it was queued is treated as failing again (attempts count),
// so a service that never comes back does not keep jobs queued for ever.
func Later(err error, d time.Duration) error { return later{err, d} }

// IsLater reports whether err asks to wait (Later), and for how long.
func IsLater(err error) (time.Duration, bool) {
	var l later
	if errors.As(err, &l) {
		return l.after, true
	}
	return 0, false
}

// MaxWait is how long jobs.Later can keep a job waiting.
const MaxWait = 7 * 24 * time.Hour

// minLater is the shortest wait for Later, so a mistaken zero cannot spin.
const minLater = 5 * time.Second

type kind struct {
	handler Handler
	workers int
	timeout time.Duration
	// reserved workers take only jobs at minPriority or above (Reserve).
	reserved    int
	minPriority int
}

// Runner owns the workers.
type Runner struct {
	Store *store.Store
	Log   *slog.Logger
	// Idle is how long a worker waits before looking again when the queue is
	// empty and nobody has called Wake.
	Idle time.Duration

	// FailedForGood, when set, hears each job that used its last attempt.
	FailedForGood func(kind string, payload []byte, err error)

	kinds map[string]kind
	wake  chan struct{}
}

func New(st *store.Store, log *slog.Logger) *Runner {
	return &Runner{Store: st, Log: log, Idle: 5 * time.Second, kinds: map[string]kind{}, wake: make(chan struct{}, 1)}
}

// Handle registers a kind of job with its number of workers and a time limit per attempt.
func (r *Runner) Handle(name string, workers int, timeout time.Duration, h Handler) {
	r.kinds[name] = kind{handler: h, workers: workers, timeout: timeout}
}

// Reserve adds n workers to a registered kind that take only jobs at
// minPriority or above, so urgent work never waits behind a backlog that
// keeps the other workers busy. When nothing urgent is queued they idle. A
// second call replaces the first; n <= 0 removes them.
func (r *Runner) Reserve(name string, n, minPriority int) {
	k, ok := r.kinds[name]
	if !ok {
		panic(fmt.Sprintf("jobs: Reserve before Handle for %q", name))
	}
	k.reserved, k.minPriority = max(n, 0), minPriority
	r.kinds[name] = k
}

// Workers reports a kind's workers: all of them, and how many of those are
// reserved for urgent jobs.
func (r *Runner) Workers(name string) (total, reserved int) {
	k := r.kinds[name]
	return k.workers + k.reserved, k.reserved
}

// Enqueue adds a job and wakes the workers.
func (r *Runner) Enqueue(name string, payload any, o store.JobOptions) error {
	if _, ok := r.kinds[name]; !ok {
		return fmt.Errorf("jobs: no handler for %q", name)
	}
	if err := r.Store.Enqueue(name, payload, o); err != nil {
		return err
	}
	r.Wake()
	return nil
}

// Wake makes idle workers look at the queue now.
func (r *Runner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Run starts the workers and blocks until ctx is cancelled and they have stopped.
func (r *Runner) Run(ctx context.Context) {
	if n, err := r.Store.RequeueStale(time.Now()); err != nil {
		r.Log.Error("jobs: requeue stale", "err", err)
	} else if n > 0 {
		r.Log.Info("jobs: returned interrupted jobs to the queue", "count", n)
	}
	// One broadcast channel per wake-up, so every idle worker hears it.
	var mu sync.Mutex
	bell := make(chan struct{})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-r.wake:
				mu.Lock()
				close(bell)
				bell = make(chan struct{})
				mu.Unlock()
			}
		}
	}()
	listen := func() chan struct{} { mu.Lock(); defer mu.Unlock(); return bell }

	var wg sync.WaitGroup
	worker := func(name string, k kind, minPriority int64) {
		defer wg.Done()
		for ctx.Err() == nil {
			ch := listen()
			job, err := r.Store.ClaimAt([]string{name}, minPriority)
			if err != nil {
				r.Log.Error("jobs: claim", "kind", name, "err", err)
			}
			if job != nil {
				r.run(ctx, k, job)
				continue
			}
			select {
			case <-ctx.Done():
			case <-ch:
			case <-time.After(r.Idle):
			}
		}
	}
	for name, k := range r.kinds {
		for i := 0; i < k.workers; i++ {
			wg.Add(1)
			go worker(name, k, math.MinInt64)
		}
		for i := 0; i < k.reserved; i++ {
			wg.Add(1)
			go worker(name, k, int64(k.minPriority))
		}
	}
	wg.Wait()
}

func (r *Runner) run(ctx context.Context, k kind, job *store.Job) {
	start := time.Now()
	jctx, cancel := context.WithTimeout(ctx, k.timeout)
	err := safely(func() error { return k.handler(jctx, job.Payload) })
	cancel()
	log := r.Log.With("kind", job.Kind, "job", job.ID, "attempt", job.Attempts, "took", time.Since(start).Round(time.Millisecond))
	switch {
	case err == nil:
		if err := r.Store.Done(job.ID); err != nil {
			log.Error("jobs: mark done", "err", err)
		}
		log.Debug("job done")
	case ctx.Err() != nil:
		// Shutting down: not the job's fault. Leave it running; start-up requeues it.
		log.Info("job interrupted by shutdown")
	default:
		retry := time.Now().Add(Backoff(job.Attempts))
		var p permanent
		var l later
		if errors.As(err, &l) && (job.CreatedAt.IsZero() || time.Since(job.CreatedAt) < MaxWait) {
			retry = time.Now().Add(max(l.after, minLater))
			if e := r.Store.Defer(job.ID, err.Error(), retry); e != nil {
				log.Error("jobs: put back", "err", e)
			}
			log.Debug("job waits", "err", err, "retry_in", time.Until(retry).Round(time.Second))
			return
		}
		if errors.As(err, &p) {
			retry = time.Now()
			job.Attempts = job.MaxAttempts
			if e := r.Store.FailPermanently(job.ID, err.Error()); e != nil {
				log.Error("jobs: mark failed", "err", e)
			}
		} else if e := r.Store.Fail(job.ID, err.Error(), retry); e != nil {
			log.Error("jobs: mark failed", "err", e)
		}
		if job.Attempts >= job.MaxAttempts {
			log.Error("job failed for good", "err", err)
			if r.FailedForGood != nil {
				r.FailedForGood(job.Kind, job.Payload, err)
			}
		} else {
			log.Warn("job failed, will retry", "err", err, "retry_in", time.Until(retry).Round(time.Second))
		}
	}
}

// Backoff is the wait before attempt n+1: 30 s, 2 min, 8 min, 32 min, then 2 h.
func Backoff(attempts int) time.Duration {
	d := 30 * time.Second
	for i := 1; i < attempts && d < 2*time.Hour; i++ {
		d *= 4
	}
	return min(d, 2*time.Hour)
}

func safely(fn func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v\n%s", p, debug.Stack())
		}
	}()
	return fn()
}

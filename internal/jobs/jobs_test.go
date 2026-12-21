// SPDX-License-Identifier: AGPL-3.0-or-later

package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/store"
)

func TestRunner(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	r := New(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.Idle = 20 * time.Millisecond

	var ok, flaky, bad, panicked atomic.Int32
	r.Handle("ok", 2, time.Second, func(ctx context.Context, p json.RawMessage) error { ok.Add(1); return nil })
	r.Handle("flaky", 1, time.Second, func(ctx context.Context, p json.RawMessage) error {
		if flaky.Add(1) == 1 {
			return errors.New("first time fails")
		}
		return nil
	})
	r.Handle("bad", 1, time.Second, func(ctx context.Context, p json.RawMessage) error {
		bad.Add(1)
		return Permanent(errors.New("never works"))
	})
	r.Handle("panics", 1, time.Second, func(ctx context.Context, p json.RawMessage) error {
		panicked.Add(1)
		panic("oops")
	})
	if err := r.Enqueue("unknown", nil, store.JobOptions{}); err == nil {
		t.Fatal("enqueued a kind with no handler")
	}
	for i := 0; i < 5; i++ {
		r.Enqueue("ok", i, store.JobOptions{})
	}
	r.Enqueue("flaky", 1, store.JobOptions{})
	r.Enqueue("bad", 1, store.JobOptions{})
	r.Enqueue("panics", 1, store.JobOptions{MaxAttempts: 1})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (ok.Load() < 5 || bad.Load() < 1 || panicked.Load() < 1 || flaky.Load() < 1) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop")
	}
	if ok.Load() != 5 || bad.Load() != 1 || panicked.Load() != 1 {
		t.Fatalf("ok=%d bad=%d panics=%d", ok.Load(), bad.Load(), panicked.Load())
	}
	// flaky failed once and waits for its backoff: it must not have been retried immediately
	if flaky.Load() != 1 {
		t.Fatalf("flaky ran %d times, backoff ignored", flaky.Load())
	}
	if Backoff(1) != 30*time.Second || Backoff(3) != 8*time.Minute || Backoff(20) != 2*time.Hour {
		t.Fatalf("backoff: %v %v %v", Backoff(1), Backoff(3), Backoff(20))
	}
}

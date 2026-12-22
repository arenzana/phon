// SPDX-License-Identifier: AGPL-3.0-or-later

package jobs

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/store"
)

// A reserved worker runs an urgent job while every ordinary worker is busy
// with backlog, and never takes backlog itself.
func TestReserve(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "r.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	r := New(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.Idle = 20 * time.Millisecond

	release := make(chan struct{})
	urgentDone := make(chan struct{})
	var backlogRunning, backlogMax atomic.Int32
	r.Handle("render", 1, 5*time.Second, func(ctx context.Context, p json.RawMessage) error {
		var what string
		json.Unmarshal(p, &what)
		if what == "urgent" {
			close(urgentDone)
			return nil
		}
		n := backlogRunning.Add(1)
		for {
			m := backlogMax.Load()
			if n <= m || backlogMax.CompareAndSwap(m, n) {
				break
			}
		}
		defer backlogRunning.Add(-1)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	})
	r.Reserve("render", 1, 100)
	if total, reserved := r.Workers("render"); total != 2 || reserved != 1 {
		t.Fatalf("workers: %d total, %d reserved", total, reserved)
	}
	for i := 0; i < 3; i++ {
		r.Enqueue("render", "backlog", store.JobOptions{Priority: 10})
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	defer func() {
		cancel()
		<-done
	}()

	deadline := time.Now().Add(2 * time.Second)
	for backlogRunning.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // the reserved worker has looked at the queue by now
	if n := backlogMax.Load(); n != 1 {
		t.Fatalf("%d backlog jobs ran at once with one ordinary worker: the reserved one took backlog", n)
	}

	r.Enqueue("render", "urgent", store.JobOptions{Priority: 100})
	select {
	case <-urgentDone:
	case <-time.After(2 * time.Second):
		t.Fatal("the urgent job waited behind the running backlog")
	}
	close(release)
}

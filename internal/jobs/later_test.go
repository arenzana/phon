// SPDX-License-Identifier: AGPL-3.0-or-later

package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"phon/internal/store"
)

func laterEnv(t *testing.T) (*store.Store, *Runner, *time.Time) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Now()
	st.Now = func() time.Time { return now }
	return st, New(st, slog.New(slog.NewTextHandler(io.Discard, nil))), &now
}

func jobInfo(t *testing.T, st *store.Store, kind string) store.JobInfo {
	t.Helper()
	_, list, err := st.JobOverview(100)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range list {
		if j.Kind == kind {
			return j
		}
	}
	t.Fatalf("no %s job", kind)
	return store.JobInfo{}
}

// A job that waits (Later) keeps its attempts however often it waits, is
// never marked failed for it, and runs again after the wait it asked for.
func TestLaterKeepsAttempts(t *testing.T) {
	st, r, now := laterEnv(t)
	var answer error
	failed := 0
	r.FailedForGood = func(string, []byte, error) { failed++ }
	r.Handle("stt", 1, time.Second, func(context.Context, json.RawMessage) error { return answer })
	if err := r.Enqueue("stt", 1, store.JobOptions{MaxAttempts: 2}); err != nil {
		t.Fatal(err)
	}
	k := r.kinds["stt"]
	answer = Later(errors.New("ai: speech worker offline"), time.Minute)
	for i := 0; i < 10; i++ {
		j, err := st.Claim([]string{"stt"})
		if err != nil || j == nil {
			t.Fatalf("round %d: claim %v %v", i, j, err)
		}
		if j.Attempts != 1 {
			t.Fatalf("round %d: attempts %d, want 1 (waiting must not count)", i, j.Attempts)
		}
		r.run(context.Background(), k, j)
		info := jobInfo(t, st, "stt")
		if info.Status != "queued" || info.Attempts != 0 || info.LastError == "" {
			t.Fatalf("round %d: after waiting %+v", i, info)
		}
		if d := time.Until(time.UnixMilli(info.RunAfter)); d < 50*time.Second || d > 70*time.Second {
			t.Fatalf("round %d: runs again in %v, want about a minute", i, d)
		}
		// The store clock jumps ahead each round; first it is before the wait ends.
		if i == 0 {
			if j, _ := st.Claim([]string{"stt"}); j != nil {
				t.Fatal("claimed before its wait was over")
			}
		}
		*now = time.Now().Add(2 * time.Minute)
	}
	if failed != 0 {
		t.Fatalf("failed for good %d times while waiting", failed)
	}
	// Real errors still count: two attempts and it is done for.
	answer = errors.New("bad audio")
	for i := 0; i < 2; i++ {
		*now = now.Add(3 * time.Hour)
		j, _ := st.Claim([]string{"stt"})
		if j == nil {
			t.Fatalf("attempt %d not claimable", i+1)
		}
		r.run(context.Background(), k, j)
	}
	if info := jobInfo(t, st, "stt"); info.Status != "failed" || failed != 1 {
		t.Fatalf("after two real failures: %+v, failed %d", info, failed)
	}
}

// Waiting has a limit: a job queued more than MaxWait ago fails as usual.
func TestLaterGivesUpAfterMaxWait(t *testing.T) {
	st, r, now := laterEnv(t)
	r.Handle("stt", 1, time.Second, func(context.Context, json.RawMessage) error {
		return Later(errors.New("ai: speech worker offline"), time.Minute)
	})
	*now = time.Now().Add(-MaxWait - time.Hour)
	r.Enqueue("stt", 1, store.JobOptions{MaxAttempts: 1})
	*now = time.Now()
	j, _ := st.Claim([]string{"stt"})
	r.run(context.Background(), r.kinds["stt"], j)
	if info := jobInfo(t, st, "stt"); info.Status != "failed" {
		t.Fatalf("still waiting after MaxWait: %+v", info)
	}
}

// A follow-up queued while the job ran takes its place when it waits, and
// RunDeferredNow wakes waiting jobs.
func TestDeferFollowupAndWake(t *testing.T) {
	st, r, now := laterEnv(t)
	r.Handle("stt", 1, time.Second, func(context.Context, json.RawMessage) error {
		return Later(errors.New("ai: speech worker offline"), time.Hour)
	})
	r.Enqueue("stt", 1, store.JobOptions{Dedupe: "stt:1"})
	j, _ := st.Claim([]string{"stt"})
	r.Enqueue("stt", 2, store.JobOptions{Dedupe: "stt:1"}) // asked again while it runs
	r.run(context.Background(), r.kinds["stt"], j)
	counts, list, _ := st.JobOverview(100)
	if len(list) != 1 || list[0].Payload != "2" || list[0].Status != "queued" {
		t.Fatalf("jobs after waiting with a follow-up: %+v %+v", counts, list)
	}
	j, _ = st.Claim([]string{"stt"})
	r.run(context.Background(), r.kinds["stt"], j)
	if j, _ := st.Claim([]string{"stt"}); j != nil {
		t.Fatal("ran before its wait")
	}
	if n, err := st.RunDeferredNow([]string{"stt"}, "ai: speech worker"); err != nil || n != 1 {
		t.Fatalf("woke %d, %v", n, err)
	}
	*now = now.Add(time.Millisecond)
	if j, _ := st.Claim([]string{"stt"}); j == nil {
		t.Fatal("not ready after waking")
	}
}

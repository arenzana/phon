// SPDX-License-Identifier: AGPL-3.0-or-later

package podping

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

type countingTransport struct{ n atomic.Int64 }

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return http.DefaultTransport.RoundTrip(r)
}

// TestLive is a smoke test against the real public nodes. It is skipped
// unless PODPING_LIVE is set, to a duration such as "90s":
//
//	PODPING_LIVE=90s go test ./internal/podping/ -run TestLive -v
//
// PODPING_LIVE_BACK=200 additionally starts that many blocks behind the head
// to exercise catch-up.
func TestLive(t *testing.T) {
	v := os.Getenv("PODPING_LIVE")
	if v == "" {
		t.Skip("set PODPING_LIVE=90s to run against real Hive nodes")
	}
	dur, err := time.ParseDuration(v)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()

	tr := &countingTransport{}
	l := &Listener{
		Client: &http.Client{Timeout: 30 * time.Second, Transport: tr},
		Log:    slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	if back := os.Getenv("PODPING_LIVE_BACK"); back != "" {
		n, err := strconv.ParseInt(back, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		p := newPoolForTest(l)
		head, err := p.head(ctx)
		if err != nil {
			t.Fatal(err)
		}
		l.Start = head - n
	}

	var (
		blocks  []int64
		events  int
		delays  []time.Duration
		keys    = map[string]int{}
		reasons = map[string]int{}
		media   = map[string]int{}
		accts   = map[string]int{}
	)
	begin := time.Now()
	l.OnBlock = func(n int64) { blocks = append(blocks, n) }
	err = l.Run(ctx, func(ev Event) {
		events++
		delays = append(delays, time.Since(ev.Time))
		keys[Key(ev.URL)]++
		reasons[ev.Reason]++
		media[ev.Medium]++
		accts[ev.Account]++
	})
	elapsed := time.Since(begin)
	if ctx.Err() == nil {
		t.Fatalf("Run returned early: %v", err)
	}
	if len(blocks) == 0 {
		t.Fatal("no blocks processed")
	}
	for i := 1; i < len(blocks); i++ {
		if blocks[i] != blocks[i-1]+1 {
			t.Errorf("gap or repeat: %d then %d", blocks[i-1], blocks[i])
		}
	}
	slices.Sort(delays)
	pct := func(p int) time.Duration {
		if len(delays) == 0 {
			return 0
		}
		return delays[(len(delays)-1)*p/100].Round(10 * time.Millisecond)
	}
	t.Logf("ran %v: %d blocks (%d..%d), %d requests (%.2f/s)", elapsed.Round(time.Second),
		len(blocks), blocks[0], blocks[len(blocks)-1], tr.n.Load(), float64(tr.n.Load())/elapsed.Seconds())
	t.Logf("%d events, %d distinct feeds (%.0f%% repeats), %.1f events/min",
		events, len(keys), 100*float64(events-len(keys))/float64(max(events, 1)), float64(events)/elapsed.Minutes())
	t.Logf("delay from block time to receipt: min %v  p50 %v  p90 %v  max %v", pct(0), pct(50), pct(90), pct(100))
	t.Logf("reasons %v  media %v", reasons, media)
	t.Logf("accounts %v", accts)
}

func newPoolForTest(l *Listener) *pool {
	ll := *l
	ll.defaults()
	return newPool(&ll)
}

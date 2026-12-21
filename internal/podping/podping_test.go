// SPDX-License-Identifier: AGPL-3.0-or-later

package podping

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The live fixture: 12 consecutive blocks recorded from api.hive.blog.
const (
	liveFirst  = 112659233
	liveLast   = 112659244
	liveEvents = 28 // distinct (account, feed) pairs per block, summed
)

func fixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fixtureBlocks returns the raw blocks of a recorded get_block_range response.
func fixtureBlocks(t testing.TB, name string) []json.RawMessage {
	t.Helper()
	var r struct {
		Result struct {
			Blocks []json.RawMessage `json:"blocks"`
		} `json:"result"`
	}
	if err := json.Unmarshal(fixture(t, name), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Result.Blocks) == 0 {
		t.Fatalf("%s: no blocks", name)
	}
	return r.Result.Blocks
}

// fakeNode is a Hive API node serving recorded blocks.
type fakeNode struct {
	t      testing.TB
	srv    *httptest.Server
	blocks map[int64]json.RawMessage
	dgp    map[string]json.RawMessage // recorded get_dynamic_global_properties result
	follow []byte

	head  atomic.Int64 // highest block it admits to having
	calls atomic.Int64
	// fail, if set, may answer the request itself and return true.
	fail atomic.Pointer[func(w http.ResponseWriter, method string) bool]
}

func newFakeNode(t testing.TB, fixtures ...string) *fakeNode {
	f := &fakeNode{t: t, blocks: map[int64]json.RawMessage{}, follow: fixture(t, "following.json")}
	for _, name := range fixtures {
		for _, raw := range fixtureBlocks(t, name) {
			var b block
			if err := json.Unmarshal(raw, &b); err != nil {
				t.Fatal(err)
			}
			n, _, err := b.header()
			if err != nil {
				t.Fatal(err)
			}
			f.blocks[n] = raw
			if n > f.head.Load() {
				f.head.Store(n)
			}
		}
	}
	var dgp struct {
		Result map[string]json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(fixture(t, "dgp.json"), &dgp); err != nil {
		t.Fatal(err)
	}
	f.dgp = dgp.Result
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeNode) setFail(fn func(w http.ResponseWriter, method string) bool) {
	if fn == nil {
		f.fail.Store(nil)
		return
	}
	f.fail.Store(&fn)
}

func (f *fakeNode) serve(w http.ResponseWriter, r *http.Request) {
	f.calls.Add(1)
	var req struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	body, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if fn := f.fail.Load(); fn != nil && (*fn)(w, req.Method) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "condenser_api.get_dynamic_global_properties":
		res := map[string]json.RawMessage{}
		for k, v := range f.dgp {
			res[k] = v
		}
		res["head_block_number"] = json.RawMessage(fmt.Sprint(f.head.Load()))
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": res})
	case "condenser_api.get_following":
		w.Write(f.follow)
	case "block_api.get_block_range":
		var p struct {
			Start int64 `json:"starting_block_num"`
			Count int64 `json:"count"`
		}
		json.Unmarshal(req.Params, &p)
		if p.Count > 1000 {
			w.Write(fixture(f.t, "error_count.json"))
			return
		}
		out := []json.RawMessage{}
		for n := p.Start; n < p.Start+p.Count && n <= f.head.Load(); n++ {
			b, ok := f.blocks[n]
			if !ok {
				break
			}
			out = append(out, b)
		}
		if len(out) == 0 {
			w.Write(fixture(f.t, "empty_range.json"))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"blocks": out}})
	default:
		http.Error(w, "unknown method", http.StatusNotFound)
	}
}

// run is a Listener under test and what it produced.
type run struct {
	mu     sync.Mutex
	events []Event
	blocks []int64
	cancel context.CancelFunc
	done   chan error
}

func (r *run) snapshot() ([]Event, []int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events), slices.Clone(r.blocks)
}

// start runs l with test timings until stopAt has been processed (or the
// test calls r.cancel).
func start(t *testing.T, l *Listener, stopAt int64) *run {
	t.Helper()
	fast := func(d *time.Duration, v time.Duration) {
		if *d == 0 {
			*d = v
		}
	}
	fast(&l.pollInterval, 5*time.Millisecond)
	fast(&l.minInterval, time.Millisecond)
	fast(&l.backoffBase, 5*time.Millisecond)
	fast(&l.backoffMax, 20*time.Millisecond)
	fast(&l.stallAfter, 10*time.Second)
	if l.Log == nil {
		l.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	r := &run{cancel: cancel, done: make(chan error, 1)}
	l.OnBlock = func(n int64) {
		r.mu.Lock()
		r.blocks = append(r.blocks, n)
		r.mu.Unlock()
		if n == stopAt {
			cancel()
		}
	}
	go func() {
		r.done <- l.Run(ctx, func(ev Event) {
			r.mu.Lock()
			r.events = append(r.events, ev)
			r.mu.Unlock()
		})
	}()
	return r
}

// wait returns once Run has returned, failing the test if it was not through
// cancellation.
func (r *run) wait(t *testing.T) ([]Event, []int64) {
	t.Helper()
	select {
	case err := <-r.done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run returned %v, want context.Canceled", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not return")
	}
	return r.snapshot()
}

func wantSequence(t *testing.T, got []int64, first, last int64) {
	t.Helper()
	var want []int64
	for n := first; n <= last; n++ {
		want = append(want, n)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("blocks processed = %v, want %d..%d without gaps or repeats", got, first, last)
	}
}

func TestParseVersions(t *testing.T) {
	at := func(s string) time.Time {
		tm, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return tm
	}
	tests := []struct {
		file string // recorded block containing the payload
		desc string
		want []Event
	}{
		{"hist_53652083.json", `unversioned {"url"}`, []Event{{
			URL: "https://anchor.fm/s/42c5e3f0/podcast/rss", Reason: "update", Medium: "podcast",
			Account: "hivehydra", Block: 53652083, Time: at("2021-05-06T12:30:09Z")}}},
		{"hist_54924977.json", `{"v":2,"r":1,"urls"}`, []Event{{
			URL: "https://feeds.buzzsprout.com/1155515.rss", Reason: "update", Medium: "podcast",
			Account: "podping.bol", Block: 54924977, Time: at("2021-06-19T18:34:54Z")}}},
		{"hist_55195915.json", `0.3 {"reason":"feed_update","urls"}`, []Event{{
			URL: "https://feeds.buzzsprout.com/1067875.rss", Reason: "update", Medium: "podcast",
			Account: "podping.aaa", Block: 55195915, Time: at("2021-06-29T04:40:12Z")}}},
		{"hist_66711257.json", `1.0 pp_podcast_update {"iris"}`, []Event{{
			URL: "https://3speak.tv/rss/rair2.xml", Reason: "update", Medium: "podcast",
			Account: "podping.bol", Block: 66711257, Time: at("2022-08-04T02:16:48Z")}}},
		{"hist_65148905.json", `1.0 pp_podcast_live`, []Event{{
			URL: "http://mp3s.nashownotes.com/pc20rss.xml", Reason: "live", Medium: "podcast",
			Account: "podping.live", Block: 65148905, Time: at("2022-06-10T17:32:18Z")}}},
		{"hist_65151321.json", `1.0 pp_podcast_liveEnd`, []Event{{
			URL: "http://mp3s.nashownotes.com/pc20rss.xml", Reason: "liveEnd", Medium: "podcast",
			Account: "podping.live", Block: 65151321, Time: at("2022-06-10T19:33:15Z")}}},
		{"hist_75167347.json", `1.1 pp_music_live with timestampNs, sessionId`, []Event{{
			URL: "https://feeds.podcastindex.org/100retro.xml", Reason: "live", Medium: "music",
			Account: "podping.aaa", Block: 75167347, Time: at("2023-05-25T04:00:33Z")}}},
		{"hist_68738740.json", `pplt_podcast_live is test traffic`, nil},
		{"hist_69185311.json", `pplt_audiobookL_newIRI is test traffic`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			var b block
			if err := json.Unmarshal(fixtureBlocks(t, tt.file)[0], &b); err != nil {
				t.Fatal(err)
			}
			n, tm, err := b.header()
			if err != nil {
				t.Fatal(err)
			}
			got := b.events(n, tm)
			if !slices.Equal(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestParsePing(t *testing.T) {
	big := `{"version":"1.1","medium":"podcast","reason":"update","iris":["https://example.com/` + strings.Repeat("a", maxPayloadBytes) + `"]}`
	longURL := "https://example.com/" + strings.Repeat("a", maxURLBytes)
	tests := []struct {
		name, id, json string
		want           []string // "reason medium url"
	}{
		{"current", "pp_podcast_update", `{"version":"1.1","medium":"podcast","reason":"update","iris":["https://a.example/f","https://b.example/f"],"timestampNs":1797679703239588864,"sessionId":13314878473155623517}`,
			[]string{"update podcast https://a.example/f", "update podcast https://b.example/f"}},
		{"0.2 single url", "podping", `{"version":"0.2","num_urls":1,"url":"https://a.example/f"}`, []string{"update podcast https://a.example/f"}},
		{"0.2 urls", "podping", `{"version":"0.2","num_urls":2,"urls":["https://a.example/f","https://b.example/f"]}`,
			[]string{"update podcast https://a.example/f", "update podcast https://b.example/f"}},
		{"medium and reason from id", "pp_video_liveEnd", `{"iris":["https://a.example/f"]}`, []string{"liveEnd video https://a.example/f"}},
		{"payload wins over id", "pp_podcast_update", `{"medium":"music","reason":"live","iris":["https://a.example/f"]}`, []string{"live music https://a.example/f"}},
		{"space trimmed", "pp_podcast_update", `{"iris":["  https://a.example/f \n"]}`, []string{"update podcast https://a.example/f"}},
		{"iris as a bare string", "pp_podcast_update", `{"iris":"https://a.example/f"}`, []string{"update podcast https://a.example/f"}},
		{"non-string entries skipped", "pp_podcast_update", `{"iris":[1,null,{"x":1},"https://a.example/f",""]}`, []string{"update podcast https://a.example/f"}},
		{"wrong-typed fields ignored", "pp_podcast_update", `{"version":1.1,"medium":["x"],"reason":{},"iris":["https://a.example/f"]}`, []string{"update podcast https://a.example/f"}},
		{"over-long url dropped", "pp_podcast_update", `{"iris":["` + longURL + `","https://a.example/f"]}`, []string{"update podcast https://a.example/f"}},
		{"control characters dropped", "pp_podcast_update", `{"iris":["https://a.example/f\u0000x"]}`, nil},
		{"odd medium rejected", "pp_podcast_update", `{"medium":"pod cast<script>","iris":["https://a.example/f"]}`, nil},
		{"startup", "pp_startup", `{"server_account":"podping.aaa","message":"Podping startup complete","uuid":"x","hive":"https://api.hive.blog","v":"1.4.1"}`, nil},
		{"old startup", "podping-startup", `{"url":"https://a.example/f"}`, nil},
		{"livetest", "podping-livetest", `{"version":"0.3","num_urls":1,"reason":"feed_update","urls":["https://a.example/f"]}`, nil},
		{"unrelated id", "sm_claim_reward", `{"url":"https://a.example/f"}`, nil},
		{"not json", "pp_podcast_update", `{"iris":["https://a.example/f"`, nil},
		{"json array", "pp_podcast_update", `["https://a.example/f"]`, nil},
		{"empty", "pp_podcast_update", ``, nil},
		{"no urls", "pp_podcast_update", `{"version":"1.1","medium":"podcast","reason":"update","iris":[]}`, nil},
		{"oversized payload", "pp_podcast_update", big, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, ev := range parsePing(&customJSON{ID: tt.id, JSON: tt.json, RequiredPostingAuths: []string{"podping.aaa"}}) {
				if ev.Account != "podping.aaa" {
					t.Errorf("account = %q", ev.Account)
				}
				got = append(got, ev.Reason+" "+ev.Medium+" "+ev.URL)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}

	t.Run("url count capped", func(t *testing.T) {
		var urls []string
		for i := range maxURLsPerPing + 50 {
			urls = append(urls, fmt.Sprintf("u%d", i))
		}
		j, _ := json.Marshal(map[string]any{"iris": urls})
		if len(j) > maxPayloadBytes {
			t.Fatalf("test payload too big: %d", len(j))
		}
		if got := len(parsePing(&customJSON{ID: "pp_podcast_update", JSON: string(j)})); got != maxURLsPerPing {
			t.Errorf("got %d events, want %d", got, maxURLsPerPing)
		}
	})
}

// Both operation encodings decode to the same thing, and operations that are
// not custom_json, or are garbage, do not break the block.
func TestOperationEncodings(t *testing.T) {
	const blk = `{"block_id":"0000000a00","timestamp":"2026-01-02T03:04:05","transactions":[
	  {"operations":[{"type":"custom_json_operation","value":{"id":"pp_podcast_update","json":"{\"iris\":[\"https://a.example/1\"]}","required_auths":[],"required_posting_auths":["x"]}}]},
	  {"operations":[["custom_json",{"id":"pp_podcast_update","json":"{\"iris\":[\"https://a.example/2\"]}","required_auths":["y"],"required_posting_auths":[]}]]},
	  {"operations":[{"type":"vote_operation","value":{"voter":"a"}},["transfer",{"from":"a"}],7,"x",[1],{"type":"custom_json_operation","value":"nope"}]},
	  {"operations":[{"type":"custom_json_operation","value":{"id":"pp_podcast_update","json":"{\"iris\":[\"HTTP://A.example/1/\"]}","required_posting_auths":["x"]}}]}
	]}`
	var b block
	if err := json.Unmarshal([]byte(blk), &b); err != nil {
		t.Fatal(err)
	}
	n, tm, err := b.header()
	if err != nil || n != 10 {
		t.Fatalf("header = %d, %v", n, err)
	}
	var got []string
	for _, ev := range b.events(n, tm) {
		got = append(got, ev.Account+" "+ev.URL)
	}
	// The fourth transaction repeats the first feed (same Key) and is dropped.
	want := []string{"x https://a.example/1", "y https://a.example/2"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestKey(t *testing.T) {
	tests := []struct{ in, want string }{
		{"https://feeds.example.com/show.xml", "feeds.example.com/show.xml"},
		{"http://feeds.example.com/show.xml", "feeds.example.com/show.xml"},
		{"  HTTPS://Feeds.Example.COM/Show.xml \n", "feeds.example.com/Show.xml"},
		{"https://example.com/feed/", "example.com/feed"},
		{"https://example.com/", "example.com"},
		{"https://example.com", "example.com"},
		{"https://example.com:443/feed", "example.com/feed"},
		{"http://example.com:80/feed", "example.com/feed"},
		{"http://example.com:8080/feed", "example.com:8080/feed"},
		{"https://example.com:80/feed", "example.com:80/feed"},
		{"https://example.com./feed", "example.com/feed"},
		{"https://example.com/feed?id=1&x=Y", "example.com/feed?id=1&x=Y"},
		{"https://example.com/feed/?id=1", "example.com/feed?id=1"},
		{"https://example.com/feed#frag", "example.com/feed"},
		{"https://user:Secret@example.com/feed", "user:Secret@example.com/feed"},
		{"https://example.com/a%20b/feed", "example.com/a%20b/feed"},
		{"https://[2001:DB8::1]:443/feed", "[2001:db8::1]/feed"},
		{"ipfs://Qm123/feed", "ipfs://qm123/feed"},
		{"podcast:guid:917393e3", "podcast:guid:917393e3"},
		{" not a url ", "not a url"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := Key(tt.in); got != tt.want {
			t.Errorf("Key(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestRunStreamsRecordedBlocks(t *testing.T) {
	n := newFakeNode(t, "live_range.json")
	r := start(t, &Listener{Nodes: []string{n.srv.URL}, Start: liveFirst}, liveLast)
	events, blocks := r.wait(t)

	wantSequence(t, blocks, liveFirst, liveLast)
	if len(events) != liveEvents {
		t.Fatalf("got %d events, want %d", len(events), liveEvents)
	}
	first := Event{
		URL: "https://www.spreaker.com/show/2883202/episodes/feed", Reason: "update", Medium: "podcast",
		Account: "podping.ddd", Block: liveFirst, Time: time.Date(2026, 12, 19, 11, 35, 15, 0, time.UTC),
	}
	if events[0] != first {
		t.Errorf("first event = %+v, want %+v", events[0], first)
	}
	if !slices.IsSortedFunc(events, func(a, b Event) int { return int(a.Block - b.Block) }) {
		t.Error("events are not in block order")
	}
}

func TestRunStartsAtHead(t *testing.T) {
	n := newFakeNode(t, "live_range.json")
	n.head.Store(liveFirst + 4)
	r := start(t, &Listener{Nodes: []string{n.srv.URL}}, liveLast)
	// Let it reach the head, then let the chain grow one block at a time.
	for h := int64(liveFirst + 5); h <= liveLast; h++ {
		time.Sleep(10 * time.Millisecond)
		n.head.Store(h)
	}
	_, blocks := r.wait(t)
	wantSequence(t, blocks, liveFirst+4, liveLast)
}

func TestRunFailsOver(t *testing.T) {
	for _, tt := range []struct {
		name string
		fail func(w http.ResponseWriter, method string) bool
	}{
		{"http 500", func(w http.ResponseWriter, _ string) bool {
			http.Error(w, "boom", http.StatusInternalServerError)
			return true
		}},
		{"rpc error", func(w http.ResponseWriter, _ string) bool {
			w.Write(fixture(t, "error_count.json"))
			return true
		}},
		{"not json", func(w http.ResponseWriter, _ string) bool {
			io.WriteString(w, "<html>502 Bad Gateway</html>")
			return true
		}},
		{"blocks only fail", func(w http.ResponseWriter, method string) bool {
			if method != "block_api.get_block_range" {
				return false
			}
			http.Error(w, "boom", http.StatusBadGateway)
			return true
		}},
		{"wrong blocks", func(w http.ResponseWriter, method string) bool {
			if method != "block_api.get_block_range" {
				return false
			}
			w.Write(fixture(t, "hist_66711257.json"))
			return true
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bad := newFakeNode(t, "live_range.json")
			bad.setFail(tt.fail)
			good := newFakeNode(t, "live_range.json")
			r := start(t, &Listener{Nodes: []string{bad.srv.URL, good.srv.URL}, Start: liveFirst}, liveLast)
			events, blocks := r.wait(t)
			wantSequence(t, blocks, liveFirst, liveLast)
			if len(events) != liveEvents {
				t.Errorf("got %d events, want %d", len(events), liveEvents)
			}
			if bad.calls.Load() == 0 {
				t.Error("the first node was never tried")
			}
		})
	}
}

// A dead first node (connection refused) must not stop the listener either.
func TestRunFailsOverFromDeadNode(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	good := newFakeNode(t, "live_range.json")
	r := start(t, &Listener{Nodes: []string{dead.URL, good.srv.URL}, Start: liveFirst}, liveLast)
	_, blocks := r.wait(t)
	wantSequence(t, blocks, liveFirst, liveLast)
}

func TestRunHonours429(t *testing.T) {
	limited := newFakeNode(t, "live_range.json")
	limited.setFail(func(w http.ResponseWriter, _ string) bool {
		w.Header().Set("Retry-After", "30")
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return true
	})
	good := newFakeNode(t, "live_range.json")
	good.head.Store(liveFirst)
	r := start(t, &Listener{Nodes: []string{limited.srv.URL, good.srv.URL}, Start: liveFirst}, liveLast)
	// Many polls go by; with only the 20 ms test backoff the limited node
	// would be retried over and over, with Retry-After it is left alone.
	for h := int64(liveFirst + 1); h <= liveLast; h++ {
		time.Sleep(30 * time.Millisecond)
		good.head.Store(h)
	}
	_, blocks := r.wait(t)
	wantSequence(t, blocks, liveFirst, liveLast)
	if c := limited.calls.Load(); c != 1 {
		t.Errorf("rate-limited node was called %d times, want 1", c)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		in   string
		want time.Duration
	}{
		{"", 0}, {"7", 7 * time.Second}, {" 120 ", 2 * time.Minute}, {"-5", 0}, {"soon", 0},
		{"Sat, 19 Dec 2026 12:00:45 GMT", 45 * time.Second},
		{"Sat, 19 Dec 2026 11:00:00 GMT", 0},
	} {
		if got := retryAfter(tt.in, now); got != tt.want {
			t.Errorf("retryAfter(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestBackoff(t *testing.T) {
	for n := 1; n < 40; n++ {
		ceil := min(time.Second<<min(n-1, 20), time.Minute)
		for range 50 {
			if d := backoff(n, time.Second, time.Minute); d < ceil/2 || d > ceil {
				t.Fatalf("backoff(%d) = %v, want within [%v, %v]", n, d, ceil/2, ceil)
			}
		}
	}
}

// An outage in the middle of the stream: every node fails for a while, the
// chain moves on, and the listener picks up exactly where it stopped.
func TestRunResumesAfterOutage(t *testing.T) {
	n := newFakeNode(t, "live_range.json")
	n.head.Store(liveFirst + 3)
	r := start(t, &Listener{Nodes: []string{n.srv.URL}, Start: liveFirst}, liveLast)

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, b := r.snapshot(); len(b) == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never reached the first head")
		}
		time.Sleep(time.Millisecond)
	}
	n.setFail(func(w http.ResponseWriter, _ string) bool {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return true
	})
	before := n.calls.Load()
	time.Sleep(100 * time.Millisecond)
	if n.calls.Load() == before {
		t.Fatal("listener stopped trying during the outage")
	}
	n.head.Store(liveLast) // the chain kept going meanwhile
	n.setFail(nil)

	events, blocks := r.wait(t)
	wantSequence(t, blocks, liveFirst, liveLast)
	if len(events) != liveEvents {
		t.Errorf("got %d events, want %d", len(events), liveEvents)
	}
}

// A restart with a persisted cursor behind the head catches up in batches.
func TestRunCatchesUpInBatches(t *testing.T) {
	n := newFakeNode(t, "live_range.json")
	r := start(t, &Listener{Nodes: []string{n.srv.URL}, Start: liveFirst, batch: 5}, liveLast)
	events, blocks := r.wait(t)
	wantSequence(t, blocks, liveFirst, liveLast)
	if len(events) != liveEvents {
		t.Errorf("got %d events, want %d", len(events), liveEvents)
	}
}

func TestRunCatchUpCap(t *testing.T) {
	const cap = 30 * time.Second // 10 blocks
	t.Run("beyond the cap jumps to head", func(t *testing.T) {
		n := newFakeNode(t, "live_range.json")
		var logs strings.Builder
		l := &Listener{Nodes: []string{n.srv.URL}, Start: liveLast - 10, MaxCatchUp: cap,
			Log: slog.New(slog.NewTextHandler(&logs, nil))}
		r := start(t, l, liveLast)
		_, blocks := r.wait(t)
		wantSequence(t, blocks, liveLast, liveLast)
		if !strings.Contains(logs.String(), "skipping to head") || !strings.Contains(logs.String(), "skipped_blocks=10") {
			t.Errorf("gap was not logged:\n%s", logs.String())
		}
	})
	t.Run("within the cap replays everything", func(t *testing.T) {
		n := newFakeNode(t, "live_range.json")
		r := start(t, &Listener{Nodes: []string{n.srv.URL}, Start: liveLast - 9, MaxCatchUp: cap}, liveLast)
		_, blocks := r.wait(t)
		wantSequence(t, blocks, liveLast-9, liveLast)
	})
	t.Run("default cap is 30 minutes", func(t *testing.T) {
		n := newFakeNode(t, "live_range.json")
		// 601 blocks behind is too far, and those blocks are not even asked for.
		r := start(t, &Listener{Nodes: []string{n.srv.URL}, Start: liveLast - 600}, liveLast)
		_, blocks := r.wait(t)
		wantSequence(t, blocks, liveLast, liveLast)
	})
	t.Run("cursor beyond the head resets to head", func(t *testing.T) {
		n := newFakeNode(t, "live_range.json")
		r := start(t, &Listener{Nodes: []string{n.srv.URL}, Start: liveLast + 1_000_000}, liveLast)
		_, blocks := r.wait(t)
		wantSequence(t, blocks, liveLast, liveLast)
	})
}

// A node that answers but has stopped following the chain is abandoned.
func TestRunFailsOverFromStalledNode(t *testing.T) {
	stuck := newFakeNode(t, "live_range.json")
	stuck.head.Store(liveFirst + 2)
	good := newFakeNode(t, "live_range.json")
	r := start(t, &Listener{Nodes: []string{stuck.srv.URL, good.srv.URL}, Start: liveFirst, stallAfter: 30 * time.Millisecond}, liveLast)
	_, blocks := r.wait(t)
	wantSequence(t, blocks, liveFirst, liveLast)
}

func TestRunFiltersUnauthorisedAccounts(t *testing.T) {
	// Block 53652083 holds a ping from "hivehydra", which the podping account
	// no longer follows.
	for _, tt := range []struct {
		name     string
		allowAny bool
		noList   bool
		want     int
	}{
		{"default drops it", false, false, 0},
		{"AllowAnyAccount keeps it", true, false, 1},
		{"fails open when the list cannot be loaded", false, true, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			n := newFakeNode(t, "hist_53652083.json")
			if tt.noList {
				n.setFail(func(w http.ResponseWriter, method string) bool {
					if method != "condenser_api.get_following" {
						return false
					}
					http.Error(w, "no hivemind here", http.StatusInternalServerError)
					return true
				})
			}
			r := start(t, &Listener{Nodes: []string{n.srv.URL}, Start: 53652083, AllowAnyAccount: tt.allowAny}, 53652083)
			events, blocks := r.wait(t)
			wantSequence(t, blocks, 53652083, 53652083)
			if len(events) != tt.want {
				t.Errorf("got %d events, want %d: %+v", len(events), tt.want, events)
			}
		})
	}
}

func TestRunCancellation(t *testing.T) {
	check := func(t *testing.T, l *Listener, settle time.Duration) {
		t.Helper()
		r := start(t, l, -1)
		time.Sleep(settle)
		r.cancel()
		begin := time.Now()
		r.wait(t)
		if d := time.Since(begin); d > time.Second {
			t.Errorf("Run took %v to return after cancellation", d)
		}
	}
	t.Run("while idle at head", func(t *testing.T) {
		n := newFakeNode(t, "live_range.json")
		check(t, &Listener{Nodes: []string{n.srv.URL}, pollInterval: time.Hour, minInterval: time.Hour}, 50*time.Millisecond)
	})
	t.Run("while backing off", func(t *testing.T) {
		dead := httptest.NewServer(http.NotFoundHandler())
		dead.Close()
		check(t, &Listener{Nodes: []string{dead.URL}, backoffBase: time.Hour, backoffMax: time.Hour}, 50*time.Millisecond)
	})
	t.Run("during a request", func(t *testing.T) {
		release := make(chan struct{})
		hung := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(func() { close(release); hung.Close() })
		check(t, &Listener{Nodes: []string{hung.URL}}, 50*time.Millisecond)
	})
	t.Run("already cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		l := &Listener{Nodes: []string{"http://127.0.0.1:1"}}
		if err := l.Run(ctx, func(Event) { t.Error("emit called") }); !errors.Is(err, context.Canceled) {
			t.Errorf("Run = %v, want context.Canceled", err)
		}
	})
}

// The zero Listener must pick up its defaults without the caller's struct
// being written to (Run may be restarted from another goroutine).
func TestDefaults(t *testing.T) {
	var l Listener
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	l.Run(ctx, func(Event) {})
	if l.Nodes != nil || l.Client != nil || l.Log != nil || l.MaxCatchUp != 0 {
		t.Errorf("Run modified the caller's Listener: %+v", l)
	}
	l.defaults()
	if len(l.Nodes) == 0 || l.Client == nil || l.Log == nil || l.MaxCatchUp != 30*time.Minute || l.batch != 100 ||
		l.minInterval != time.Second || l.pollInterval != 3*time.Second {
		t.Errorf("bad defaults: %+v", l)
	}
}

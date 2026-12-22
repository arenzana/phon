// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/events"
	"phon/internal/store"
)

type env struct {
	t       *testing.T
	st      *store.Store
	srv     *httptest.Server
	fetched []int64
	queued  []int64
	subbed  []int64 // shows passed to Subscribed
	admin   int64
	api     *Server
}

// The tests stand in for the auth middleware with an X-User header.
func newEnv(t *testing.T) *env {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, st: st}
	e.admin, _ = st.CreateUser("admin", true)
	uid := func(r *http.Request) (int64, bool) {
		id, err := strconv.ParseInt(r.Header.Get("X-User"), 10, 64)
		return id, err == nil
	}
	s := &Server{
		Store: st, Hub: events.NewHub(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		UserID:     uid,
		IsAdmin:    func(r *http.Request) bool { id, _ := uid(r); return id == e.admin },
		FetchNow:   func(id int64) { e.fetched = append(e.fetched, id) },
		Queued:     func(_, ep int64, _ string) { e.queued = append(e.queued, ep) },
		Subscribed: func(_, show int64) { e.subbed = append(e.subbed, show) },
		ParseOPML: func(r io.Reader) ([]Outline, error) {
			b, _ := io.ReadAll(r)
			var out []Outline
			for _, line := range strings.Fields(string(b)) {
				out = append(out, Outline{Title: line, FeedURL: line})
			}
			return out, nil
		},
	}
	e.api = s
	mux := http.NewServeMux()
	s.Routes(mux)
	e.srv = httptest.NewServer(mux)
	t.Cleanup(func() { e.srv.Close(); st.Close() })
	return e
}

func (e *env) do(user int64, method, path string, body any, out any) int {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if user != 0 {
		req.Header.Set("X-User", strconv.FormatInt(user, 10))
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if out != nil && res.StatusCode < 300 {
		if err := json.Unmarshal(raw, out); err != nil {
			e.t.Fatalf("%s %s: bad JSON %q: %v", method, path, raw, err)
		}
	}
	return res.StatusCode
}

func TestAPIFlow(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.st.CreateUser("alice", false)
	bob, _ := e.st.CreateUser("bob", false)

	if code := e.do(0, "GET", "/api/library", nil, nil); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	// subscribing accepts what people paste and asks for an immediate fetch
	var show store.Show
	if code := e.do(alice, "POST", "/api/subscriptions", map[string]string{"feed_url": "feed://example.com/rss?token=abc"}, &show); code != 201 {
		t.Fatalf("subscribe: %d", code)
	}
	if len(e.fetched) != 1 || e.fetched[0] != show.ID || !show.Private {
		t.Fatalf("subscribe side effects: fetched %v show %+v", e.fetched, show)
	}
	if len(e.subbed) != 1 || e.subbed[0] != show.ID {
		t.Fatalf("subscribe did not ask to prepare the newest episode: %v", e.subbed)
	}
	for _, badURL := range []string{"", "not a url", "ftp://x.example/feed", "http://localhost"} {
		if code := e.do(alice, "POST", "/api/subscriptions", map[string]string{"feed_url": badURL}, nil); code != 400 {
			t.Errorf("feed %q: %d", badURL, code)
		}
	}
	// OPML import
	var imp struct {
		Added   int
		Skipped []string
	}
	if code := e.do(alice, "POST", "/api/opml", "https://a.example/feed https://b.example/feed nonsense", &imp); code != 200 || imp.Added != 2 || len(imp.Skipped) != 1 {
		t.Fatalf("opml: %d %+v", code, imp)
	}
	if code := e.do(alice, "POST", "/api/opml", strings.Repeat("https://x.example/feed ", maxOPMLFeeds+1), nil); code != 400 {
		t.Fatalf("an OPML of %d feeds: %d", maxOPMLFeeds+1, code)
	}
	// a feed arrives
	now := time.Now()
	res, err := e.st.ApplyFetch(show.ID, store.ShowUpdate{Title: "The Show", ImageURL: "https://img.example/a.jpg", Next: now, Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: now.Add(-time.Hour), EnclosureURL: "https://cdn.example/1.mp3?token=abc", Duration: 1800},
		{GUID: "2", Title: "Two", PublishedAt: now, EnclosureURL: "https://cdn.example/2.mp3?token=abc", Duration: 1800},
	}})
	if err != nil {
		t.Fatal(err)
	}
	two := res.NewEpisodes[1]
	var inbox []store.Episode
	e.do(alice, "GET", "/api/inbox", nil, &inbox)
	if len(inbox) != 1 || inbox[0].Title != "Two" || inbox[0].ShowTitle != "The Show" || inbox[0].ImageURL == "" {
		t.Fatalf("inbox: %+v", inbox)
	}
	// nothing the API returns may carry the private URLs
	for _, p := range []string{"/api/inbox", "/api/library", "/api/shows/" + strconv.FormatInt(show.ID, 10), "/api/episodes/" + strconv.FormatInt(two, 10), "/api/sync"} {
		req, _ := http.NewRequest("GET", e.srv.URL+p, nil)
		req.Header.Set("X-User", strconv.FormatInt(alice, 10))
		r, _ := http.DefaultClient.Do(req)
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if bytes.Contains(b, []byte("token=abc")) {
			t.Errorf("%s leaks a private URL", p)
		}
	}
	// but the owner can export their OPML
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/opml", nil)
	req.Header.Set("X-User", strconv.FormatInt(alice, 10))
	r, _ := http.DefaultClient.Do(req)
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !bytes.Contains(b, []byte("https://example.com/rss?token=abc")) {
		t.Errorf("OPML export lacks the feed: %s", b)
	}

	// triage: move it into the Queue
	ep := "/api/episodes/" + strconv.FormatInt(two, 10)
	var got store.Episode
	if code := e.do(alice, "PUT", ep+"/state", map[string]any{"state": "queued"}, &got); code != 200 || got.State != "queued" {
		t.Fatalf("queue: %d %+v", code, got)
	}
	if len(e.queued) != 1 || e.queued[0] != two {
		t.Fatalf("Queued hook: %v", e.queued)
	}
	if code := e.do(alice, "PUT", ep+"/state", map[string]any{"state": "bogus"}, nil); code != 400 {
		t.Fatalf("bogus state: %d", code)
	}
	var applied map[string]bool
	e.do(alice, "PUT", ep+"/position", map[string]any{"position": 321.5, "at": now.UnixMilli()}, &applied)
	if !applied["applied"] {
		t.Fatal("position not applied")
	}
	// bob does not subscribe: alice's episode and show do not exist for him
	for _, c := range []struct{ method, path string }{
		{"GET", ep}, {"PUT", ep + "/state"}, {"PUT", ep + "/position"}, {"GET", ep + "/chapters"}, {"GET", ep + "/audio"},
		{"GET", "/api/shows/" + strconv.FormatInt(show.ID, 10)}, {"GET", "/api/shows/" + strconv.FormatInt(show.ID, 10) + "/episodes"},
		{"DELETE", "/api/shows/" + strconv.FormatInt(show.ID, 10)},
	} {
		if code := e.do(bob, c.method, c.path, map[string]any{"state": "queued", "position": 1}, nil); code != 404 {
			t.Errorf("bob %s %s: %d, want 404", c.method, c.path, code)
		}
	}
	// sync delta
	var full, delta store.Changes
	e.do(alice, "GET", "/api/sync", nil, &full)
	e.do(alice, "PUT", ep+"/state", map[string]any{"state": "played"}, nil)
	e.do(alice, "GET", "/api/sync?since="+strconv.FormatInt(full.Seq, 10), nil, &delta)
	if len(delta.Episodes) != 1 || delta.Episodes[0].State != "played" || delta.Episodes[0].Position != 321.5 {
		t.Fatalf("delta: %+v", delta.Episodes)
	}
	// profile
	var me store.User
	if code := e.do(alice, "PATCH", "/api/me", map[string]string{"theme": "slate", "accent": "#3046D9"}, &me); code != 200 || me.Theme != "slate" {
		t.Fatalf("patch me: %d %+v", code, me)
	}
	if code := e.do(alice, "PATCH", "/api/me", map[string]string{"theme": "midnight"}, nil); code != 400 {
		t.Fatalf("dropped theme accepted: %d", code)
	}
	// admin area
	if code := e.do(alice, "GET", "/api/admin/users", nil, nil); code != 403 {
		t.Fatalf("non-admin in admin area: %d", code)
	}
	var users []store.AdminUser
	if code := e.do(e.admin, "GET", "/api/admin/users", nil, &users); code != 200 || len(users) != 3 {
		t.Fatalf("admin users: %d %+v", code, users)
	}
	if code := e.do(e.admin, "PATCH", "/api/admin/users/"+strconv.FormatInt(e.admin, 10), map[string]bool{"is_admin": false}, nil); code != 409 {
		t.Fatalf("demote last admin: %d", code)
	}
	if code := e.do(alice, "PUT", "/api/admin/ai/keys/anthropic", map[string]string{"key": "k"}, nil); code != 403 {
		t.Fatalf("non-admin set a server key: %d", code)
	}
	var ai map[string]json.RawMessage
	if code := e.do(e.admin, "PUT", "/api/admin/ai/keys/fireworks", map[string]string{"key": "k"}, nil); code != 400 {
		t.Fatalf("another provider: %d", code)
	}
	if code := e.do(e.admin, "PUT", "/api/admin/ai/keys/anthropic", map[string]any{"key": "server-secret-0123456789", "limit_micros": 5_000_000}, &ai); code != 200 ||
		bytes.Contains(ai["keys"], []byte("server-secret")) || !bytes.Contains(ai["keys"], []byte(`"has_key":true`)) || !bytes.Contains(ai["keys"], []byte(`"limit_micros":5000000`)) {
		t.Fatalf("admin set key: %d %s", code, ai["keys"])
	}
	if !bytes.Contains(ai["jobs"], []byte(`"runs":"Desert Ant Voz"`)) {
		t.Fatalf("jobs: %s", ai["jobs"])
	}
	if code := e.do(alice, "PUT", "/api/ai/keys/anthropic", map[string]string{"key": "mine"}, nil); code != 410 {
		t.Fatalf("user key: %d", code)
	}
	if code := e.do(alice, "GET", "/api/ai", nil, &ai); code != 200 || !bytes.Contains(ai["jobs"], []byte("Claude Haiku 5.5")) {
		t.Fatalf("user stack: %d %s", code, ai["jobs"])
	}
}

func TestEvents(t *testing.T) {
	e := newEnv(t)
	u, _ := e.st.CreateUser("u", false)
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/events", nil)
	req.Header.Set("X-User", strconv.FormatInt(u, 10))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	got := make(chan string, 4)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := res.Body.Read(buf)
			if n > 0 {
				got <- string(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	<-got // the retry preamble
	e.do(u, "PATCH", "/api/me", map[string]string{"theme": "night"}, nil)
	select {
	case s := <-got:
		if !strings.Contains(s, "event: change") {
			t.Fatalf("unexpected event %q", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no change event")
	}
}

func TestAPNsDeviceEndpoints(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.st.CreateUser("alice", false)
	tok := strings.Repeat("ef", 32)
	if c := e.do(alice, "POST", "/api/apns/devices", map[string]string{"token": "nothex", "environment": "sandbox"}, nil); c != 400 {
		t.Fatalf("bad token: %d", c)
	}
	dev := map[string]string{"token": tok, "environment": "sandbox", "bundle_id": "fm.phon.app", "device": "Alice's iPhone", "platform": "ios"}
	if c := e.do(alice, "POST", "/api/apns/devices", dev, nil); c != 204 {
		t.Fatalf("register: %d", c)
	}
	if c := e.do(alice, "POST", "/api/apns/devices", dev, nil); c != 204 {
		t.Fatalf("register again: %d", c)
	}
	var info struct {
		Native []map[string]any `json:"native_devices"`
	}
	e.do(alice, "GET", "/api/push", nil, &info)
	if len(info.Native) != 1 || info.Native[0]["device"] != "Alice's iPhone" || info.Native[0]["token"] != nil {
		t.Fatalf("push info: %+v", info.Native)
	}
	if info.Native[0]["encrypted"] != false {
		t.Fatalf("no key yet: %+v", info.Native[0])
	}
	// An iPad with a push key (the relay seals alerts to it).
	dev["platform"], dev["push_key"] = "ipados", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	if c := e.do(alice, "POST", "/api/apns/devices", dev, nil); c != 204 {
		t.Fatalf("ipados with key: %d", c)
	}
	e.do(alice, "GET", "/api/push", nil, &info)
	if info.Native[0]["encrypted"] != true || info.Native[0]["platform"] != "ipados" {
		t.Fatalf("encrypted: %+v", info.Native[0])
	}
	dev["push_key"] = "bm90IDMyIGJ5dGVz"
	if c := e.do(alice, "POST", "/api/apns/devices", dev, nil); c != 400 {
		t.Fatalf("bad key: %d", c)
	}
	delete(dev, "push_key")
	if c := e.do(alice, "DELETE", "/api/apns/devices", map[string]string{"token": tok}, nil); c != 204 {
		t.Fatalf("unregister: %d", c)
	}
	e.do(alice, "GET", "/api/push", nil, &info)
	if len(info.Native) != 0 {
		t.Fatalf("still listed: %+v", info.Native)
	}
}

func TestAnalysisDocument(t *testing.T) {
	e := newEnv(t)
	u, _ := e.st.CreateUser("u", false)
	show, _, _ := e.st.EnsureShow("https://example.com/feed")
	e.st.Subscribe(u, show, true)
	res, _ := e.st.ApplyFetch(show, store.ShowUpdate{Title: "S", Language: "en", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/a.mp3"}}})
	ep := res.NewEpisodes[0]
	e.st.PutTranscript(ep, store.TranscriptSTT, "voz", "en", []byte(`[{"start":0,"end":5,"text":"hi","speaker_id":"s1"}]`))
	e.st.ReplaceChapters(ep, "generated", []store.NewChapter{{Kind: "content", Title: "Intro", Start: 0, End: 30}, {Kind: "sponsor", Title: "Sponsor", Start: 30, End: 90}})
	if c := e.do(u, "GET", "/api/episodes/"+strconv.FormatInt(ep, 10)+"/analysis", nil, nil); c != 503 {
		t.Fatalf("no analysis configured: %d", c)
	}
	e.api.Analysis = func(_, _ int64, _ bool) (any, error) { return nil, nil }
	if c := e.do(u, "GET", "/api/episodes/"+strconv.FormatInt(ep, 10)+"/analysis", nil, nil); c != 404 {
		t.Fatalf("not ready: %d", c)
	}
	var playing []bool
	e.api.Analysis = func(_, _ int64, p bool) (any, error) {
		playing = append(playing, p)
		return map[string]any{"version": 2, "silences": []map[string]float64{{"start": 1, "end": 2}}}, nil
	}
	// Being played (the player asks, or the position was reported lately):
	// missing pieces are refreshed at play priority.
	path := "/api/episodes/" + strconv.FormatInt(ep, 10) + "/analysis"
	e.do(u, "GET", path, nil, nil)
	e.do(u, "GET", path+"?for=player", nil, nil)
	e.st.SetPosition(u, ep, 60, time.Now().Add(-20*time.Minute).UnixMilli())
	e.do(u, "GET", path, nil, nil)
	e.st.SetPosition(u, ep, 90, time.Now().UnixMilli())
	e.do(u, "GET", path, nil, nil)
	if !slices.Equal(playing, []bool{false, true, false, true}) {
		t.Fatalf("playing: %v", playing)
	}
	var doc struct {
		Version    int   `json:"version"`
		EpisodeID  int64 `json:"episode_id"`
		Language   struct{ Feed, Spoken string }
		Transcript struct{ URL, Source string }
		Speakers   struct{ Count int }
		Chapters   struct {
			URL    string
			Count  int
			ByKind map[string]int `json:"by_kind"`
			Skips  []struct {
				Kind       string
				Start, End float64
			}
		}
	}
	if c := e.do(u, "GET", "/api/episodes/"+strconv.FormatInt(ep, 10)+"/analysis", nil, &doc); c != 200 {
		t.Fatalf("analysis: %d", c)
	}
	if doc.Version != 2 || doc.EpisodeID != ep || doc.Language.Feed != "en" || doc.Transcript.Source != "stt" ||
		doc.Speakers.Count != 1 || doc.Chapters.Count != 2 || doc.Chapters.ByKind["sponsor"] != 1 || len(doc.Chapters.Skips) != 1 || doc.Chapters.Skips[0].Start != 30 {
		t.Fatalf("doc: %+v", doc)
	}

	// A client that says it applies effects itself is recorded as such:
	// no renders ahead for a user with only such clients.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/me", nil)
	req.Header.Set("X-User", strconv.FormatInt(u, 10))
	req.Header.Set("Wilco-Device", "iphone-1")
	req.Header.Set("X-Wilco-Client", "native")
	if r, err := http.DefaultClient.Do(req); err != nil || r.StatusCode != 200 {
		t.Fatalf("me: %v", err)
	}
	if e.st.WantsRenders(u) {
		t.Fatal("a native-only user wants renders")
	}
}

func TestEventsEndWhenSignedOut(t *testing.T) {
	old := keepaliveEvery
	keepaliveEvery = 50 * time.Millisecond
	defer func() { keepaliveEvery = old }()
	e := newEnv(t)
	var revoked atomic.Bool
	inner := e.api.UserID
	e.api.UserID = func(r *http.Request) (int64, bool) {
		if revoked.Load() {
			return 0, false
		}
		return inner(r)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/events", nil)
	req.Header.Set("X-User", strconv.FormatInt(e.admin, 10))
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("events: %v %v", res, err)
	}
	done := make(chan struct{})
	go func() { io.Copy(io.Discard, res.Body); close(done) }()
	revoked.Store(true)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream outlived its session")
	}
}

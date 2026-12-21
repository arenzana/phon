// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"phon/internal/store"
)

func TestShares(t *testing.T) {
	e := newEnv(t)
	e.api.Origin = "https://phon.example"
	e.api.RenderShareCard = func(c ShareCard, format string, dark bool) ([]byte, error) {
		return []byte("PNG:" + c.Kind + ":" + format + ":" + strconv.FormatBool(dark)), nil
	}
	pub := http.NewServeMux()
	pub.HandleFunc("GET /api/shares/{id}", e.api.ShareJSON)
	pub.HandleFunc("GET /s/{id}", e.api.SharePage)
	pub.HandleFunc("GET /og/{file}", e.api.ShareImage)
	ps := httptest.NewServer(pub)
	defer ps.Close()

	alice, _ := e.st.CreateUser("alice", false)
	bob, _ := e.st.CreateUser("bob", false)
	show, _, _ := e.st.EnsureShow("https://example.com/feed.xml")
	e.st.Subscribe(alice, show, false)
	res, _ := e.st.ApplyFetch(show, store.ShowUpdate{Title: "The Show", Next: time.Now(), Episodes: []store.EpisodeUpdate{{
		GUID: "g1", Title: "Episode <One>", PublishedAt: time.Now(), Duration: 3600, EnclosureURL: "https://cdn.example.com/1.mp3", EnclosureType: "audio/mpeg"}}})
	ep := res.NewEpisodes[0]
	e.st.PutTranscript(ep, "stt", "parakeet", "en", []byte(`[{"start":370,"end":380,"speaker":"A","text":"The clip is the new unit of listening."},{"start":380,"end":390,"text":"Everyone shares a minute."}]`))

	type links struct {
		ID     string            `json:"id"`
		URL    string            `json:"url"`
		Images map[string]string `json:"images"`
	}
	var l links
	if c := e.do(bob, "POST", "/api/shares", map[string]any{"kind": "episode", "episode_id": ep}, nil); c != 404 {
		t.Fatalf("someone else's episode: %d", c)
	}
	if c := e.do(alice, "POST", "/api/shares", map[string]any{"kind": "quote", "episode_id": ep, "start": 370, "end": 390, "quote": "words nobody said"}, nil); c != 400 {
		t.Fatalf("invented quote: %d", c)
	}
	if c := e.do(alice, "POST", "/api/shares", map[string]any{"kind": "quote", "episode_id": ep, "start": 1000, "end": 1010, "quote": "the new unit of listening"}, nil); c != 400 {
		t.Fatalf("quote at the wrong time: %d", c)
	}
	if c := e.do(alice, "POST", "/api/shares", map[string]any{"kind": "quote", "episode_id": ep, "start": 370, "end": 390, "quote": "…the clip is the new unit of listening. Everyone shares", "speaker": "Ana", "theme": "dark"}, &l); c != 201 {
		t.Fatalf("quote: %d", c)
	}
	if len(l.ID) != 8 || l.URL != "https://phon.example/s/"+l.ID || !strings.HasSuffix(l.Images["story"], ".png?theme=dark") || !strings.Contains(l.Images["square"], "/og/"+l.ID+"-sq.") {
		t.Fatalf("links: %+v", l)
	}

	get := func(path string) (*http.Response, string) {
		r, err := http.Get(ps.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		return r, string(b)
	}
	r, page := get("/s/" + l.ID)
	if r.StatusCode != 200 || r.Header.Get("Set-Cookie") != "" || !strings.Contains(r.Header.Get("Cache-Control"), "max-age=300") {
		t.Fatalf("page: %d %v", r.StatusCode, r.Header)
	}
	for _, want := range []string{"Episode &lt;One&gt;", "Everyone shares", "Ana", `property="og:image" content="https://phon.example/og/` + l.ID + `.`, "https://cdn.example.com/1.mp3", "Open in Phon at 6:10", "example.com/feed.xml"} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(page, "alice") {
		t.Error("the page names the sharer")
	}

	img := strings.TrimPrefix(l.Images["og"], "https://phon.example")
	r, body := get(img)
	if r.StatusCode != 200 || body != "PNG:quote:og:true" || !strings.Contains(r.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("og image: %d %q %v", r.StatusCode, body, r.Header)
	}
	r, _ = get("/og/" + l.ID + "-story.0000000000.png")
	if r.StatusCode != 200 || r.Request.URL.Path == "/og/"+l.ID+"-story.0000000000.png" {
		t.Fatalf("an old version should redirect to the current one: %d %s", r.StatusCode, r.Request.URL)
	}

	var js map[string]any
	r, body = get("/api/shares/" + l.ID)
	if r.StatusCode != 200 || !strings.Contains(body, `"quote":"…the clip`) || !strings.Contains(body, `"guid":"g1"`) {
		t.Fatalf("json: %d %s %v", r.StatusCode, body, js)
	}
	if cc := r.Header.Get("Cache-Control"); cc != "public, max-age=300" || r.Header.Get("Set-Cookie") != "" {
		t.Fatalf("json caching: %q", cc)
	}

	// Revoked: 410 everywhere public.
	if c := e.do(alice, "DELETE", "/api/admin/shares/"+l.ID, nil, nil); c != 403 {
		t.Fatalf("non-admin revoke: %d", c)
	}
	if c := e.do(e.admin, "DELETE", "/api/admin/shares/"+l.ID, nil, nil); c != 204 {
		t.Fatalf("revoke: %d", c)
	}
	if r, _ := get("/s/" + l.ID); r.StatusCode != 410 {
		t.Fatalf("revoked page: %d", r.StatusCode)
	}
	if r, _ := get(img); r.StatusCode != 410 {
		t.Fatalf("revoked image: %d", r.StatusCode)
	}
	if r, _ := get("/s/zzzzzzzz"); r.StatusCode != 404 {
		t.Fatalf("unknown: %d", r.StatusCode)
	}

	// Private feeds are never shared.
	priv, _, _ := e.st.EnsureShow("https://user:pass@example.com/private.xml")
	e.st.Subscribe(alice, priv, false)
	if c := e.do(alice, "POST", "/api/shares", map[string]any{"kind": "show", "show_id": priv}, nil); c != 400 {
		t.Fatalf("private feed: %d", c)
	}
	// Preview without a record.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/shares/preview.png?kind=moment&episode_id="+strconv.FormatInt(ep, 10)+"&start=60&format=square", nil)
	req.Header.Set("X-User", strconv.FormatInt(alice, 10))
	pr, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	pb, _ := io.ReadAll(pr.Body)
	pr.Body.Close()
	if string(pb) != "PNG:moment:square:false" {
		t.Fatalf("preview: %d %q", pr.StatusCode, pb)
	}
}

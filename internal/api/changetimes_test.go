package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"testing"
	"time"

	"phon/internal/store"
)

// call is env.do that also returns the Phon-Applied header.
func (e *env) call(user int64, method, path string, body any, out any) (int, string) {
	e.t.Helper()
	j, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(j))
	req.Header.Set("X-User", strconv.FormatInt(user, 10))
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
	return res.StatusCode, res.Header.Get("Phon-Applied")
}

func TestChangeTimesOverHTTP(t *testing.T) {
	e := newEnv(t)
	u, _ := e.st.CreateUser("u", false)
	show, _, _ := e.st.EnsureShow("https://example.com/feed")
	if err := e.st.Subscribe(u, show, false); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	res, err := e.st.ApplyFetch(show, store.ShowUpdate{Title: "Show", Next: now, Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: now.Add(-3 * time.Hour), EnclosureURL: "https://cdn.example/1.mp3", Duration: 1800},
		{GUID: "2", Title: "Two", PublishedAt: now.Add(-2 * time.Hour), EnclosureURL: "https://cdn.example/2.mp3", Duration: 1800},
		{GUID: "3", Title: "Three", PublishedAt: now.Add(-time.Hour), EnclosureURL: "https://cdn.example/3.mp3", Duration: 1800},
	}})
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := res.NewEpisodes[0], res.NewEpisodes[1], res.NewEpisodes[2]
	old := now.Add(-time.Hour).UnixMilli()

	// state: a newer queue, then an older "played" from an offline device
	var ep store.Episode
	if code, applied := e.call(u, "PUT", fmt.Sprintf("/api/episodes/%d/state", a), map[string]any{"state": "queued"}, &ep); code != 200 || applied != "true" {
		t.Fatalf("queue: %d %q", code, applied)
	}
	e.queued = nil
	code, applied := e.call(u, "PUT", fmt.Sprintf("/api/episodes/%d/state", a), map[string]any{"state": "played", "at": old}, &ep)
	if code != 200 || applied != "false" || ep.State != store.StateQueued || len(e.queued) != 0 {
		t.Fatalf("older played: %d %q state %s", code, applied, ep.State)
	}

	// queue move: neighbour gone elsewhere, older move ignored, both without errors
	for _, id := range []int64{b, c} {
		e.call(u, "PUT", fmt.Sprintf("/api/episodes/%d/state", id), map[string]any{"state": "queued"}, nil)
	}
	var q []store.Episode
	ids := func() string {
		var out []int64
		for _, x := range q {
			out = append(out, x.ID)
		}
		return fmt.Sprint(out)
	}
	e.call(u, "PUT", fmt.Sprintf("/api/episodes/%d/state", b), map[string]any{"state": "dismissed"}, nil)
	if code, applied := e.call(u, "POST", "/api/queue/move", map[string]any{"episode_id": c, "after": b, "before": a}, &q); code != 200 || applied != "true" || ids() != fmt.Sprint([]int64{c, a}) {
		t.Fatalf("move with after gone: %d %q %s", code, applied, ids())
	}
	if code, applied := e.call(u, "POST", "/api/queue/move", map[string]any{"episode_id": c, "after": a, "at": old}, &q); code != 200 || applied != "false" || ids() != fmt.Sprint([]int64{c, a}) {
		t.Fatalf("older move: %d %q %s", code, applied, ids())
	}
	if code, applied := e.call(u, "POST", "/api/queue/move", map[string]any{"episode_id": b, "after": a}, &q); code != 200 || applied != "false" {
		t.Fatalf("move of a dismissed episode: %d %q", code, applied)
	}

	// per-show settings
	var sh store.Show
	e.call(u, "PATCH", fmt.Sprintf("/api/shows/%d", show), map[string]any{"notify": true}, &sh)
	if code, applied := e.call(u, "PATCH", fmt.Sprintf("/api/shows/%d", show), map[string]any{"notify": false, "at": old}, &sh); code != 200 || applied != "false" || !sh.Notify {
		t.Fatalf("older show patch: %d %q %+v", code, applied, sh)
	}

	// chapter skip
	if err := e.st.ReplaceChapters(a, "feed", []store.NewChapter{{Title: "Intro", Start: 0, End: 60}}); err != nil {
		t.Fatal(err)
	}
	cs, _ := e.st.Chapters(u, a)
	path := fmt.Sprintf("/api/chapters/%d", cs[0].ID)
	if code, applied := e.call(u, "PUT", path, map[string]any{"skip": true}, nil); code != 204 || applied != "true" {
		t.Fatalf("skip: %d %q", code, applied)
	}
	if code, applied := e.call(u, "PUT", path, map[string]any{"skip": false, "at": old}, nil); code != 204 || applied != "false" {
		t.Fatalf("older keep: %d %q", code, applied)
	}
	if cs, _ = e.st.Chapters(u, a); !cs[0].Skip {
		t.Fatal("older keep applied")
	}
}

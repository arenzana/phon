// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"phon/internal/ai"
	"phon/internal/jobs"
	"phon/internal/store"
)

// design notes "Who pays for AI": devices with their own key get the server's exact
// request, upload the reply, and untrusted results stay with their user.
func TestDeviceAI(t *testing.T) {
	e := newEnv(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &ai.Manager{Store: e.st, Jobs: jobs.New(e.st, log), Log: log}
	e.api.Edge = m
	alice, _ := e.st.CreateUser("alice", false)
	bob, _ := e.st.CreateUser("bob", false)
	show, _, _ := e.st.EnsureShow("https://example.com/feed")
	e.st.Subscribe(alice, show, false)
	e.st.Subscribe(bob, show, false)
	res, _ := e.st.ApplyFetch(show, store.ShowUpdate{Title: "Show", Language: "en", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/1.mp3", EnclosureType: "audio/mpeg"},
	}})
	ep := res.NewEpisodes[0]
	segs, _ := json.Marshal([]map[string]any{
		{"start": 0, "end": 9, "text": "Welcome to the show, everybody, it is good to be here."},
		{"start": 9, "end": 19, "text": "This episode is brought to you by Squarespace, build your site."},
		{"start": 19, "end": 40, "text": "Now let us talk about the new phones and what they mean for all of us today."},
	})
	if err := e.st.PutTranscript(ep, store.TranscriptSTT, "voz", "en", segs); err != nil {
		t.Fatal(err)
	}
	if h := m.ChaptersHint(alice, ep); h != "needs_key" {
		t.Fatalf("hint %q", h)
	}
	base := "/api/edge/ai/" + strconv.FormatInt(ep, 10)
	var req ai.DeviceRequest
	if c := e.do(alice, "GET", base+"/chapters", nil, &req); c != 200 || !req.Needed || req.RequestID == "" || req.Body["model"] != "claude-sonnet-5-5" {
		t.Fatalf("request %d %+v", c, req)
	}
	up := map[string]any{"spec_version": ai.SpecVersion, "request_id": req.RequestID, "model": "claude-sonnet-5-5",
		"reply": `{"chapters":[{"start_unit":0,"title":"Welcome"},{"start_unit":2,"title":"New phones"}]}`}
	if c := e.do(alice, "POST", base+"/chapters", map[string]any{"spec_version": 0, "request_id": req.RequestID, "reply": "{}"}, nil); c != 422 {
		t.Fatalf("old spec: %d", c)
	}
	if c := e.do(alice, "POST", base+"/chapters", map[string]any{"spec_version": ai.SpecVersion, "request_id": "nope", "reply": "{}"}, nil); c != 409 {
		t.Fatalf("stale request: %d", c)
	}
	var out ai.DeviceOutcome
	if c := e.do(alice, "POST", base+"/chapters", up, &out); c != 200 || out.Shared || out.Chapters != 2 {
		t.Fatalf("upload %d %+v", c, out)
	}
	ac, _ := e.st.Chapters(alice, ep)
	bc, _ := e.st.Chapters(bob, ep)
	if len(ac) != 2 || len(bc) != 0 {
		t.Fatalf("alice %d chapters, bob %d: untrusted results must stay with alice", len(ac), len(bc))
	}
	if h := m.ChaptersHint(alice, ep); h != "" {
		t.Fatalf("alice hint %q", h)
	}
	if h := m.ChaptersHint(bob, ep); h != "needs_key" {
		t.Fatalf("bob hint %q", h)
	}
	if c := e.do(alice, "GET", base+"/chapters", nil, &req); c != 200 || req.Needed || req.Reason != "yours" {
		t.Fatalf("again %+v", req)
	}
	// Trusted: shared with everyone.
	if c := e.do(e.admin, "PUT", "/api/admin/users/"+strconv.FormatInt(bob, 10)+"/ai", map[string]bool{"trusted": true}, nil); c != 200 {
		t.Fatalf("trust: %d", c)
	}
	if c := e.do(bob, "GET", base+"/sponsors", nil, &req); c != 200 || !req.Needed || req.Body["model"] != "claude-haiku-5-5" {
		t.Fatalf("sponsors request %+v", req)
	}
	up = map[string]any{"spec_version": ai.SpecVersion, "request_id": req.RequestID,
		"reply": `{"sponsors":[{"start_unit":1,"end_unit":1,"brand":"Squarespace"}]}`}
	if c := e.do(bob, "POST", base+"/sponsors", up, &out); c != 200 || !out.Shared || out.Sponsors != 1 {
		t.Fatalf("sponsors %+v", out)
	}
	ac, _ = e.st.Chapters(alice, ep)
	n := 0
	for _, c := range ac {
		if c.Kind == "sponsor" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("alice sees %d sponsor chapters from trusted bob", n)
	}
	// Covered episodes are the server's job.
	e.st.SetUserAIFlags(alice, store.AIFlags{Covered: true})
	if c := e.do(bob, "GET", base+"/chapters", nil, &req); c != 200 || req.Needed {
		t.Fatalf("covered %+v", req)
	}
	var spec map[string]any
	if c := e.do(alice, "GET", "/api/ai/spec", nil, &spec); c != 200 || spec["version"].(float64) != ai.SpecVersion {
		t.Fatalf("spec %d %v", c, spec["version"])
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"phon/internal/ai"
	"phon/internal/jobs"
	"phon/internal/store"
)

func TestEdgeAPI(t *testing.T) {
	e := newEnv(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &ai.Manager{Store: e.st, Jobs: jobs.New(e.st, log), Log: log}
	e.api.Edge = m
	alice, _ := e.st.CreateUser("alice", false)
	e.st.SetUserAIFlags(alice, store.AIFlags{Trusted: true}) // offers go to trusted users' devices only
	show, _, _ := e.st.EnsureShow("https://example.com/feed")
	e.st.Subscribe(alice, show, false)
	res, _ := e.st.ApplyFetch(show, store.ShowUpdate{Title: "Show", Language: "en", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/1.mp3", EnclosureType: "audio/mpeg"},
	}})
	ep := res.NewEpisodes[0]
	audio := filepath.Join(t.TempDir(), "a.mp3")
	os.WriteFile(audio, []byte("0123456789"), 0o644)
	e.st.PutAsset(store.Asset{EpisodeID: ep, Path: audio, Bytes: 10, SHA256: "abcdef0123456789ff", ContentType: "audio/mpeg", Duration: 600})

	var reg struct {
		Accepted []store.EdgeEngine `json:"accepted"`
		Server   bool               `json:"server_enabled"`
	}
	caps := map[string]any{"class": "mac", "model": "MacBookPro18,4", "os": "27.2.1", "app_build": 104, "charging_only": true,
		"engines": []map[string]any{
			{"job": "transcript", "engine": "voz", "version": "0.7.0", "languages": []string{"en"}, "x_realtime": 300},
			{"job": "transcript", "engine": "apple-speech", "version": "27.2", "languages": []string{"en-US"}},
		}, "use_for_analysis": true}
	if c := e.do(alice, "PUT", "/api/devices/mac-1/capabilities", caps, &reg); c != 200 {
		t.Fatalf("register: %d", c)
	}
	if len(reg.Accepted) != 1 || reg.Accepted[0].Engine != "voz" || !reg.Server {
		t.Fatalf("accepted %+v", reg)
	}
	// Open an offer the way the transcription job would.
	if _, _, err := e.st.CreateEdgeJob(ep, ai.EdgeKind, store.AssetETag(store.Asset{EpisodeID: ep, SHA256: "abcdef0123456789ff"}), "en", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var offers struct {
		Jobs []struct {
			ID int64 `json:"id"`
		} `json:"jobs"`
	}
	if c := e.do(alice, "GET", "/api/edge/jobs?device=mac-1", nil, &offers); c != 200 || len(offers.Jobs) != 1 {
		t.Fatalf("offers: %d %+v", c, offers)
	}
	id := strconv.FormatInt(offers.Jobs[0].ID, 10)
	var lease struct {
		Lease string   `json:"lease"`
		Terms []string `json:"terms"`
		Audio struct {
			URL  string `json:"url"`
			ETag string `json:"etag"`
		} `json:"audio"`
	}
	if c := e.do(alice, "POST", "/api/edge/jobs/"+id+"/lease", map[string]string{"device": "mac-1"}, &lease); c != 200 || lease.Lease == "" {
		t.Fatalf("lease: %d", c)
	}
	if lease.Audio.ETag == "" || len(lease.Terms) == 0 {
		t.Fatalf("lease %+v", lease)
	}
	if c := e.do(e.admin, "POST", "/api/edge/jobs/"+id+"/lease", map[string]string{"device": "x"}, nil); c != 404 {
		t.Fatalf("someone else's lease: %d", c)
	}
	// The audio needs the lease.
	req, _ := http.NewRequest("GET", e.srv.URL+lease.Audio.URL, nil)
	req.Header.Set("X-User", strconv.FormatInt(alice, 10))
	if r, _ := http.DefaultClient.Do(req); r.StatusCode != 409 {
		t.Fatalf("audio without lease: %d", r.StatusCode)
	}
	req.Header.Set("Wilco-Lease", lease.Lease)
	r, _ := http.DefaultClient.Do(req)
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || string(b) != "0123456789" || r.Header.Get("ETag") != lease.Audio.ETag {
		t.Fatalf("audio: %d %q", r.StatusCode, b)
	}
	if c := e.do(alice, "POST", "/api/edge/jobs/"+id+"/heartbeat", map[string]string{"lease": lease.Lease}, nil); c != 200 {
		t.Fatalf("heartbeat: %d", c)
	}
	// Upload, gzipped.
	words := make([]map[string]any, 1500)
	for i := range words {
		s := float64(i) * 0.4
		words[i] = map[string]any{"w": "word" + strconv.Itoa(i), "s": s, "e": s + 0.3}
	}
	body, _ := json.Marshal(map[string]any{"lease": lease.Lease, "engine": "voz", "version": "0.7.0", "device_class": "mac",
		"wall_seconds": 2.1, "audio_seconds": 600, "language": "en", "payload": map[string]any{"words": words}})
	var zb bytes.Buffer
	zw := gzip.NewWriter(&zb)
	zw.Write(body)
	zw.Close()
	req, _ = http.NewRequest("POST", e.srv.URL+"/api/edge/jobs/"+id+"/result", &zb)
	req.Header.Set("X-User", strconv.FormatInt(alice, 10))
	req.Header.Set("Content-Encoding", "gzip")
	r, _ = http.DefaultClient.Do(req)
	if r.StatusCode != 202 {
		b, _ := io.ReadAll(r.Body)
		t.Fatalf("upload: %d %s", r.StatusCode, b)
	}
	if tr, err := e.st.Transcript(ep, store.TranscriptSTT); err != nil || tr.Engine != "voz 0.7.0" {
		t.Fatalf("transcript %v %q", err, tr.Engine)
	}
	if c := e.do(alice, "POST", "/api/edge/jobs/"+id+"/result", string(body), nil); c != 409 {
		t.Fatalf("second upload: %d", c)
	}
	// Admin: the count and the switches.
	var st struct {
		Edge struct {
			Enabled   bool `json:"enabled"`
			JobsMonth int  `json:"jobs_month"`
			Devices   int  `json:"devices"`
		} `json:"edge"`
	}
	if c := e.do(e.admin, "PUT", "/api/admin/ai/settings", map[string]any{"edge": false, "edge_deadline_minutes": 30}, &st); c != 200 {
		t.Fatalf("settings: %d", c)
	}
	if st.Edge.Enabled || st.Edge.JobsMonth != 1 || st.Edge.Devices != 1 {
		t.Fatalf("admin edge %+v", st.Edge)
	}
	if c := e.do(e.admin, "PUT", "/api/admin/edge/engines", map[string]string{"job": "transcript", "engine": "apple-speech", "version": "27", "status": "accepted"}, nil); c != 200 {
		t.Fatalf("engine: %d", c)
	}
	if c := e.do(e.admin, "PUT", "/api/admin/edge/engines", map[string]string{"job": "transcript", "engine": "voz", "version": "0.7", "status": "maybe"}, nil); c != 400 {
		t.Fatalf("bad status: %d", c)
	}
	if c := e.do(alice, "PUT", "/api/admin/edge/engines", map[string]string{}, nil); c != 403 {
		t.Fatalf("non-admin: %d", c)
	}
	if c := e.do(alice, "POST", "/api/edge/results", map[string]any{"episode_id": ep}, nil); c != 422 {
		t.Fatalf("self upload with the server switch off: %d", c)
	}
	if c := e.do(alice, "DELETE", "/api/devices/mac-1/capabilities", nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
}

// A device transcript from a user who is not the admin, covered or trusted
// is theirs only: another subscriber of the show gets 404.
func TestEdgeUntrustedTranscriptPrivate(t *testing.T) {
	e := newEnv(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.api.Edge = &ai.Manager{Store: e.st, Jobs: jobs.New(e.st, log), Log: log}
	carol, _ := e.st.CreateUser("carol", false)
	dave, _ := e.st.CreateUser("dave", false)
	show, _, _ := e.st.EnsureShow("https://example.com/feed")
	e.st.Subscribe(carol, show, false)
	e.st.Subscribe(dave, show, false)
	res, _ := e.st.ApplyFetch(show, store.ShowUpdate{Title: "Show", Language: "en", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/1.mp3", EnclosureType: "audio/mpeg"},
	}})
	ep := res.NewEpisodes[0]
	e.st.PutAsset(store.Asset{EpisodeID: ep, Path: "/dev/null", Bytes: 10, SHA256: "abcdef0123456789ff", ContentType: "audio/mpeg", Duration: 600})
	e.st.PutEdgeDevice(carol, store.EdgeDevice{Device: "mac-c", Class: "mac", UseForAnalysis: true,
		Engines: []store.EdgeEngine{{Job: "transcript", Engine: "voz", Version: "0.7.0", Languages: []string{"en"}}}})

	words := make([]map[string]any, 1500)
	for i := range words {
		s := float64(i) * 0.4
		words[i] = map[string]any{"w": "word" + strconv.Itoa(i), "s": s, "e": s + 0.3}
	}
	var out struct {
		Status string `json:"status"`
		Shared *bool  `json:"shared"`
	}
	body := map[string]any{"episode_id": ep, "engine": "voz", "version": "0.7.0", "device_class": "mac",
		"audio_seconds": 600, "language": "en", "payload": map[string]any{"words": words}}
	if c := e.do(carol, "POST", "/api/edge/results", body, &out); c != 202 || out.Shared == nil || *out.Shared {
		t.Fatalf("upload: %d %+v", c, out)
	}
	var tr struct {
		Source  string `json:"source"`
		Private bool   `json:"private"`
	}
	if c := e.do(carol, "GET", "/api/episodes/"+strconv.FormatInt(ep, 10)+"/transcript", nil, &tr); c != 200 || !tr.Private || tr.Source != "stt" {
		t.Fatalf("carol's transcript: %d %+v", c, tr)
	}
	if c := e.do(dave, "GET", "/api/episodes/"+strconv.FormatInt(ep, 10)+"/transcript", nil, nil); c != 404 {
		t.Fatalf("dave got carol's transcript: %d", c)
	}
	if c := e.do(e.admin, "GET", "/api/episodes/"+strconv.FormatInt(ep, 10)+"/transcript", nil, nil); c != 404 {
		t.Fatalf("the admin got carol's transcript: %d", c)
	}
}

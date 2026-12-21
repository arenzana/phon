// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDebugEvents(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.st.CreateUser("alice", false)
	now := time.Now().UnixMilli()
	var res struct{ Stored int }
	code := e.do(alice, "POST", "/api/debug/events", map[string]any{
		"device": "dev-1", "ua": "Mozilla/5.0 (iPhone)",
		"events": []map[string]any{
			{"t": now - 2000, "kind": "audio.play", "episode_id": 7, "data": map[string]any{"pos": 12.5}},
			{"t": 0, "kind": "page.visibility", "data": map[string]any{"state": "hidden"}},
			{"t": now, "kind": ""}, // dropped
			{"t": now, "kind": "big", "data": map[string]any{"x": strings.Repeat("a", 5000)}},
		},
	}, &res)
	if code != 200 || res.Stored != 3 {
		t.Fatalf("ingest: %d %+v", code, res)
	}
	if code := e.do(0, "POST", "/api/debug/events", map[string]any{"events": []any{}}, nil); code != 401 {
		t.Fatalf("anonymous ingest: %d", code)
	}
	// only admins read
	if code := e.do(alice, "GET", "/api/admin/debug/events", nil, nil); code != 403 && code != 404 {
		t.Fatalf("non-admin read: %d", code)
	}
	read := func(q string) []map[string]any {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/admin/debug/events"+q, nil)
		req.Header.Set("X-User", strconv.FormatInt(e.admin, 10))
		r, err := http.DefaultClient.Do(req)
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("read %s: %v %v", q, err, r.StatusCode)
		}
		defer r.Body.Close()
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/x-ndjson") {
			t.Fatalf("content type %s", ct)
		}
		raw, _ := io.ReadAll(r.Body)
		var out []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if line == "" {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatalf("line %q: %v", line, err)
			}
			out = append(out, m)
		}
		return out
	}
	all := read("")
	if len(all) != 3 || all[0]["kind"] != "audio.play" || all[0]["episode_id"].(float64) != 7 || all[0]["device"] != "dev-1" || all[0]["ua"] != "Mozilla/5.0 (iPhone)" {
		t.Fatalf("all: %v", all)
	}
	if d := all[0]["data"].(map[string]any); d["pos"].(float64) != 12.5 {
		t.Fatalf("data: %v", d)
	}
	for _, ev := range all {
		if d := ev["data"].(map[string]any); ev["kind"] == "big" && d["truncated"] != true {
			t.Fatalf("oversized data kept: %v", ev)
		}
	}
	if got := read("?kind=audio."); len(got) != 1 {
		t.Fatalf("kind filter: %v", got)
	}
	if got := read("?user=" + strconv.FormatInt(e.admin, 10)); len(got) != 0 {
		t.Fatalf("user filter: %v", got)
	}
	if got := read("?since=1m"); len(got) != 3 {
		t.Fatalf("since filter: %d", len(got))
	}
	if err := e.st.PruneDebugEvents(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := read(""); len(got) != 0 {
		t.Fatalf("after prune: %d", len(got))
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import "testing"

// The AI page shows what each task's model resolves to and lets the admin
// pin or unpin it; /api/server publishes the families' resolved models.
func TestAdminAIModels(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.st.CreateUser("alice", false)
	type task struct {
		Choice string `json:"choice"`
		Latest bool   `json:"latest"`
		Model  string `json:"model"`
		Label  string `json:"label"`
	}
	var out struct {
		Models struct {
			Tasks    map[string]task           `json:"tasks"`
			Families map[string]map[string]any `json:"families"`
			History  []any                     `json:"history"`
		} `json:"models"`
		Jobs []struct {
			ID, Runs, Model string
		} `json:"jobs"`
	}
	if code := e.do(e.admin, "GET", "/api/admin/ai", nil, &out); code != 200 {
		t.Fatalf("GET: %d", code)
	}
	ch := out.Models.Tasks["chapters"]
	if ch.Choice != "latest:sonnet" || !ch.Latest || ch.Model != "claude-sonnet-5-5" || ch.Label != "Sonnet (latest) → Claude Sonnet 5.5" {
		t.Fatalf("chapters %+v", ch)
	}
	if out.Models.Tasks["sponsors"].Model != "claude-haiku-5-5" || out.Models.Families["opus"]["model"] != "claude-opus-5-5" || out.Models.History == nil {
		t.Fatalf("models %+v", out.Models)
	}
	for _, j := range out.Jobs {
		if j.ID == "chapters" && (j.Runs != "Claude Sonnet 5.5" || j.Model != "claude-sonnet-5-5") {
			t.Fatalf("job %+v", j)
		}
	}

	// Pin, refuse nonsense, unpin.
	if c := e.do(e.admin, "PUT", "/api/admin/ai/settings", map[string]any{"models": map[string]string{"sponsors": "claude-opus-5-5"}}, &out); c != 200 {
		t.Fatalf("pin: %d", c)
	}
	if s := out.Models.Tasks["sponsors"]; s.Latest || s.Model != "claude-opus-5-5" || s.Label != "Claude Opus 5.5" {
		t.Fatalf("pinned %+v", s)
	}
	for _, bad := range []map[string]string{{"sponsors": "gpt-5"}, {"sponsors": "latest:gemini"}, {"transcribe": "claude-opus-5-5"}} {
		if c := e.do(e.admin, "PUT", "/api/admin/ai/settings", map[string]any{"models": bad}, nil); c != 400 {
			t.Errorf("%v: %d", bad, c)
		}
	}
	if c := e.do(alice, "PUT", "/api/admin/ai/settings", map[string]any{"models": map[string]string{"sponsors": ""}}, nil); c != 403 {
		t.Errorf("non-admin: %d", c)
	}
	if c := e.do(e.admin, "PUT", "/api/admin/ai/settings", map[string]any{"models": map[string]string{"sponsors": "latest:opus"}}, &out); c != 200 || out.Models.Tasks["sponsors"].Label != "Opus (latest) → Claude Opus 5.5" {
		t.Fatalf("latest opus: %d %+v", c, out.Models.Tasks["sponsors"])
	}
	e.do(e.admin, "PUT", "/api/admin/ai/settings", map[string]any{"models": map[string]string{"sponsors": ""}}, &out)
	if out.Models.Tasks["sponsors"].Choice != "latest:haiku" {
		t.Fatalf("unpinned %+v", out.Models.Tasks["sponsors"])
	}

	var info struct {
		AIModels map[string]string `json:"ai_models"`
	}
	e.do(alice, "GET", "/api/server", nil, &info)
	if info.AIModels["haiku"] != "claude-haiku-5-5" || info.AIModels["sonnet"] != "claude-sonnet-5-5" || info.AIModels["opus"] != "claude-opus-5-5" {
		t.Fatalf("server ai_models %v", info.AIModels)
	}
}

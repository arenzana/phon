// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"phon/internal/store"
)

// fakeModels is a fake Anthropic: GET /v1/models (paginated, two a page)
// and POST /v1/messages answering per model.
type fakeModels struct {
	srv *httptest.Server
	mu  sync.Mutex
	// models in the list: id, line ("" = none), created (days), lifecycle
	models []fakeModel
	// reply per model: "ok", "badjson", "404", "400field"
	reply map[string]string
	pages int
	asked []string // models the messages endpoint was asked for
	keys  []string
}

type fakeModel struct {
	id, line  string
	day       int
	lifecycle string
}

func newFakeModels(t *testing.T) *fakeModels {
	f := &fakeModels{reply: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.keys = append(f.keys, r.Header.Get("x-api-key")+r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/models":
			f.pages++
			start := 0
			if after := r.URL.Query().Get("after_id"); after != "" {
				for i, m := range f.models {
					if m.id == after {
						start = i + 1
					}
				}
			}
			end := min(start+2, len(f.models))
			var data []map[string]any
			for _, m := range f.models[start:end] {
				d := map[string]any{"id": m.id, "type": "model", "display_name": strings.ToUpper(m.id),
					"created_at": time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, m.day).Format(time.RFC3339)}
				if m.line != "" {
					d["line"] = m.line
				}
				if m.lifecycle != "" {
					d["lifecycle"] = m.lifecycle
				}
				data = append(data, d)
			}
			page := map[string]any{"data": data, "has_more": end < len(f.models)}
			if len(data) > 0 {
				page["first_id"], page["last_id"] = data[0]["id"], data[len(data)-1]["id"]
			}
			json.NewEncoder(w).Encode(page)
		case r.Method == "POST" && r.URL.Path == "/v1/messages":
			var req struct {
				Model    string `json:"model"`
				Messages []struct {
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"messages"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			f.asked = append(f.asked, req.Model)
			task := ""
			if len(req.Messages) > 0 && len(req.Messages[0].Content) > 1 {
				task = req.Messages[0].Content[1].Text
			}
			text := `{"sponsors":[{"start_unit":2,"end_unit":4,"brand":"Northwind"}]}`
			if strings.Contains(task, "Task: chapters") {
				text = `{"chapters":[{"start_unit":0,"title":"Intro"},{"start_unit":4,"title":"Laptops"},{"start_unit":7,"title":"Mail"}]}`
			}
			switch f.reply[req.Model] {
			case "badjson":
				text = "Sure! Here are the sponsors: none"
			case "404":
				w.WriteHeader(404)
				io.WriteString(w, `{"type":"error","error":{"type":"not_found_error","message":"model: `+req.Model+`"}}`)
				return
			case "400field":
				w.WriteHeader(400)
				io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"output_config.effort: not supported on this model"}}`)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "model": req.Model,
				"content": []map[string]any{{"type": "text", "text": text}}, "stop_reason": "end_turn",
				"usage": map[string]any{"input_tokens": 1000, "output_tokens": 100}})
		default:
			w.WriteHeader(404)
			io.WriteString(w, `{"type":"error","error":{"type":"not_found_error","message":"no route"}}`)
		}
	}))
	t.Cleanup(f.srv.Close)
	old := store.AnthropicURL
	store.AnthropicURL = f.srv.URL
	t.Cleanup(func() { store.AnthropicURL = old })
	return f
}

func modelsManager(t *testing.T) (*Manager, *store.Store) {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &Manager{Store: st, Log: log}, st
}

func TestNewestByFamily(t *testing.T) {
	known := []store.KnownModel{
		{ID: "claude-haiku-5-5", Family: "haiku", CreatedAt: 10},
		{ID: "claude-haiku-6", Family: "haiku", CreatedAt: 20, Lifecycle: "active"},
		{ID: "claude-haiku-7-preview", Family: "haiku", CreatedAt: 30, Lifecycle: "deprecated"},
		{ID: "claude-opus-9", Family: "opus", CreatedAt: 40, Lifecycle: "retired"},
		{ID: "claude-opus-5-5", Family: "opus", CreatedAt: 5},
		{ID: "claude-fable-5-2", CreatedAt: 99},
	}
	n := newestByFamily(known)
	if n["haiku"].ID != "claude-haiku-6" || n["opus"].ID != "claude-opus-5-5" {
		t.Fatalf("newest = %+v", n)
	}
	if _, ok := n["sonnet"]; ok || len(n) != 2 {
		t.Fatalf("families = %+v", n)
	}
}

func TestCheckModels(t *testing.T) {
	f := newFakeModels(t)
	m, st := modelsManager(t)

	// No key: nothing resolved, the defaults stay.
	if err := m.CheckModels(context.Background()); !errors.Is(err, errNoKey) {
		t.Fatalf("no key: %v", err)
	}
	if st.TaskModel("chapters") != "claude-sonnet-5-5" || st.TaskModel("sponsors") != "claude-haiku-5-5" {
		t.Fatalf("defaults: %s %s", st.TaskModel("chapters"), st.TaskModel("sponsors"))
	}
	if st.AIModelState().Error == "" {
		t.Error("no-key reason not recorded")
	}

	if err := st.SetAIKey("anthropic", "sk-test-key-0123456789"); err != nil {
		t.Fatal(err)
	}
	f.models = []fakeModel{
		{"claude-fable-5-2", "fable", 300, "active"},
		{"claude-opus-6", "opus", 250, "deprecated"}, // newer but deprecated: skipped
		{"claude-sonnet-6", "sonnet", 200, "active"}, // newer: its canary fails
		{"claude-haiku-6", "", 190, ""},              // newer, no line given: family from the ID
		{"claude-opus-5-5", "opus", 100, "active"},
		{"claude-sonnet-5-5", "sonnet", 100, "active"},
		{"claude-haiku-5-5", "haiku", 100, "active"},
	}
	f.reply["claude-sonnet-6"] = "badjson"
	if err := m.CheckModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.pages != 4 {
		t.Errorf("pages = %d, want 4 (7 models, 2 a page)", f.pages)
	}
	if got := st.TaskModel("sponsors"); got != "claude-haiku-6" {
		t.Errorf("sponsors = %s, want the newer haiku", got)
	}
	if got := st.TaskModel("chapters"); got != "claude-sonnet-5-5" {
		t.Errorf("chapters = %s: a failed canary must keep the current model", got)
	}
	if got := st.FamilyModel("opus"); got != "claude-opus-5-5" {
		t.Errorf("opus = %s: deprecated models are skipped", got)
	}
	s := st.AIModelState()
	if fs := s.Families["sonnet"]; fs.Candidate != "claude-sonnet-6" || !strings.Contains(fs.CanaryError, "chapters canary") {
		t.Errorf("sonnet state = %+v", fs)
	}
	if fs := s.Families["haiku"]; fs.Since == 0 || fs.DisplayName != "CLAUDE-HAIKU-6" {
		t.Errorf("haiku state = %+v", fs)
	}
	if len(s.History) != 2 {
		t.Fatalf("history = %+v", s.History)
	}
	for _, h := range s.History {
		switch h.Family {
		case "haiku":
			if h.From != "claude-haiku-5-5" || h.To != "claude-haiku-6" || h.Error != "" {
				t.Errorf("haiku switch = %+v", h)
			}
		case "sonnet":
			if h.From != "claude-sonnet-5-5" || h.To != "claude-sonnet-6" || h.Error == "" {
				t.Errorf("sonnet failure = %+v", h)
			}
		}
	}
	// The canaries were charged; the key went only in the header.
	usage, _ := st.AIUsageThisMonth(0)
	var canary int64
	for _, u := range usage {
		if u.Role == RoleCanary {
			canary += u.CostMicros
		}
	}
	if canary == 0 {
		t.Error("canary cost not recorded")
	}
	for _, k := range f.keys {
		if !strings.HasSuffix(k, "sk-test-key-0123456789") { // x-api-key or Bearer, by SDK version
			t.Fatalf("key header = %q", k)
		}
	}
	if fm := st.FamilyModels(); fm["haiku"] != "claude-haiku-6" || fm["sonnet"] != "claude-sonnet-5-5" || fm["opus"] != "claude-opus-5-5" {
		t.Errorf("family models = %v", fm)
	}

	// Next day the sonnet canary passes (a 400 on a field fails it first).
	f.reply["claude-sonnet-6"] = "400field"
	m.CheckModels(context.Background())
	if st.TaskModel("chapters") != "claude-sonnet-5-5" || !strings.Contains(st.AIModelState().Families["sonnet"].CanaryError, "HTTP 400") {
		t.Errorf("400 canary: %+v", st.AIModelState().Families["sonnet"])
	}
	delete(f.reply, "claude-sonnet-6")
	m.CheckModels(context.Background())
	if st.TaskModel("chapters") != "claude-sonnet-6" || st.AIModelState().Families["sonnet"].CanaryError != "" {
		t.Errorf("chapters after a passing canary = %s %+v", st.TaskModel("chapters"), st.AIModelState().Families["sonnet"])
	}
	v := ModelsView(st)["tasks"].(map[string]TaskModelView)["chapters"]
	if !v.Latest || v.Label != "Sonnet (latest) → CLAUDE-SONNET-6" || v.Since == 0 || !v.PriceEstimated {
		t.Errorf("view = %+v", v)
	}

	// Due only once a day.
	before := f.pages
	m.CheckModelsIfDue(context.Background())
	if f.pages != before {
		t.Error("checked again within the day")
	}
}

func TestPinnedModelRetired(t *testing.T) {
	f := newFakeModels(t)
	m, st := modelsManager(t)
	st.SetAIKey("anthropic", "sk-test-key-0123456789")
	f.models = []fakeModel{
		{"claude-sonnet-5-5", "sonnet", 100, "active"},
		{"claude-sonnet-4-6", "sonnet", 50, "deprecated"},
	}
	if err := m.CheckModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAIModelChoice("chapters", "claude-nonexistent-1"); err == nil {
		t.Error("an unlisted model was pinned")
	}
	if err := st.SetAIModelChoice("chapters", "latest:gpt"); err == nil {
		t.Error("an unknown family was accepted")
	}
	if err := st.SetAIModelChoice("chapters", "claude-sonnet-4-6"); err != nil {
		t.Fatal(err)
	}
	if st.TaskModel("chapters") != "claude-sonnet-4-6" {
		t.Fatal("pinned model not used")
	}
	if w := st.AIModelState().ModelWarning("claude-sonnet-4-6"); !strings.Contains(w, "Deprecated") {
		t.Errorf("deprecated warning = %q", w)
	}
	// It disappears from the list: warned.
	f.models = f.models[:1]
	m.CheckModels(context.Background())
	if w := st.AIModelState().ModelWarning("claude-sonnet-4-6"); !strings.Contains(w, "no longer lists") {
		t.Errorf("unlisted warning = %q", w)
	}
	// A request on it is refused as not found: recorded, and made again on
	// the family's latest; later requests go there directly.
	SetModelFallback(st.MarkModelRetired)
	t.Cleanup(func() { SetModelFallback(nil) })
	f.reply["claude-sonnet-4-6"] = "404"
	c, _ := st.ResolveAI(0, RoleChapters)
	r, err := complete(context.Background(), anthropicClient(c.Key, c.BaseURL), c.Model, RoleChapters, "x", chaptersTask)
	if err != nil || r.In == 0 {
		t.Fatalf("fallback: %+v %v", r, err)
	}
	if strings.Join(f.asked, ",") != "claude-sonnet-4-6,claude-sonnet-5-5" {
		t.Errorf("asked = %v", f.asked)
	}
	if got := st.TaskModel("chapters"); got != "claude-sonnet-5-5" {
		t.Errorf("chapters after retirement = %s", got)
	}
	if st.AIModelChoice("chapters") != "claude-sonnet-4-6" {
		t.Error("the pin was dropped: the admin should see the warning and decide")
	}
	v := ModelsView(st)["tasks"].(map[string]TaskModelView)["chapters"]
	if v.Latest || v.Warning == "" || v.Model != "claude-sonnet-5-5" {
		t.Errorf("view = %+v", v)
	}
	// Unpinning restores the default.
	st.SetAIModelChoice("chapters", "")
	if st.AIModelChoice("chapters") != "latest:sonnet" {
		t.Error("default not restored")
	}
	// A 400 about a request field is not a retired model.
	f.reply["claude-sonnet-5-5"] = "400field"
	_, err = complete(context.Background(), anthropicClient(c.Key, c.BaseURL), "claude-sonnet-5-5", RoleChapters, "x", chaptersTask)
	if err == nil || modelGone(err) {
		t.Errorf("400 on a field: %v", err)
	}
}

func TestEstimatedPrice(t *testing.T) {
	if PriceEstimated("claude-haiku-5-5") {
		t.Error("a listed model is estimated")
	}
	if !PriceEstimated("claude-haiku-6") {
		t.Error("an unlisted model is not estimated")
	}
	if costMicros("claude-haiku-6", 50_000, 2_000, false) != costMicros("claude-haiku-5-5", 50_000, 2_000, false) {
		t.Error("an unknown haiku is not charged at the last known haiku price")
	}
	if costMicros("claude-opus-7", 1_000_000, 0, false) != 4_000_000 {
		t.Error("an unknown opus")
	}
	if costMicros("someone-else", 1_000_000, 0, false) != 10_000_000 {
		t.Error("no family: the most expensive rate")
	}
}

func TestModelName(t *testing.T) {
	for id, want := range map[string]string{
		"claude-sonnet-5-5":          "Claude Sonnet 5.5",
		"claude-haiku-6":             "Claude Haiku 6",
		"claude-opus-4-1-20250805":   "Claude Opus 4.1",
		"claude-sonnet-4-5-20250929": "Claude Sonnet 4.5",
	} {
		if got := ModelName(id, nil); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

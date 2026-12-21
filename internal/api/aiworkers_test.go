// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"testing"
	"time"
)

// The AI page lists the speech workers in their own field, and loads even
// when one does not answer.
func TestAdminAIWorkers(t *testing.T) {
	e := newEnv(t)
	e.api.Speech = func(context.Context) map[string]any {
		return map[string]any{"voz_up": false, "fallback_up": true, "workers": []map[string]any{
			{"name": "voz", "url_host": "gpu-box.tailnet:8080", "status": "offline", "checked_at": 1, "since": 1, "error": "connection refused"},
			{"name": "parakeet", "url_host": "parakeet:8080", "status": "online", "checked_at": 1, "since": 1},
		}}
	}
	var out struct {
		Workers []struct {
			Name    string `json:"name"`
			URLHost string `json:"url_host"`
			Status  string `json:"status"`
		} `json:"workers"`
		Keys struct {
			Desertant map[string]any `json:"desertant"`
		} `json:"keys"`
	}
	start := time.Now()
	if code := e.do(e.admin, "GET", "/api/admin/ai", nil, &out); code != 200 {
		t.Fatalf("GET /api/admin/ai: %d", code)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("slow")
	}
	if len(out.Workers) != 2 || out.Workers[0].Name != "voz" || out.Workers[0].Status != "offline" || out.Workers[0].URLHost != "gpu-box.tailnet:8080" || out.Workers[1].Status != "online" {
		t.Fatalf("workers %+v", out.Workers)
	}
	if _, dup := out.Keys.Desertant["workers"]; dup || out.Keys.Desertant["fallback_up"] != true {
		t.Fatalf("desertant %v", out.Keys.Desertant)
	}
	// Without a speech reporter the field is an empty list.
	e.api.Speech = nil
	var bare map[string]any
	e.do(e.admin, "GET", "/api/admin/ai", nil, &bare)
	if w, ok := bare["workers"].([]any); !ok || len(w) != 0 {
		t.Fatalf("workers without a reporter: %v", bare["workers"])
	}
	// Transcripts without speaker labels are counted, with the reasons.
	if sp, ok := bare["speakers"].(map[string]any); !ok || sp["unlabelled"] != float64(0) {
		t.Fatalf("speakers %v", bare["speakers"])
	}
}

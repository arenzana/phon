// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"phon/internal/store"
)

// The sound settings over HTTP: PATCH /api/me settings_patch (booleans,
// merged per key) and PATCH /api/shows/{id} (true, false or null), with the
// stored and effective values in the Show.
func TestSoundSettingsAPI(t *testing.T) {
	e := newEnv(t)
	u, _ := e.st.CreateUser("u", false)
	show, _, _ := e.st.EnsureShow("https://example.com/feed")
	if err := e.st.Subscribe(u, show, false); err != nil {
		t.Fatal(err)
	}
	var changed []int64
	e.api.AudioChanged = func(_, showID int64) { changed = append(changed, showID) }
	path := "/api/shows/" + strconv.FormatInt(show, 10)

	var sh store.Show
	if code := e.do(u, "GET", path, nil, &sh); code != 200 || sh.SoundProcessing != nil || sh.SkipSilences != nil ||
		!sh.EffectiveSoundProcessing || sh.EffectiveSkipSilences {
		t.Fatalf("defaults: %d %+v", code, sh.Subscription)
	}
	var me struct {
		Settings map[string]any `json:"settings"`
	}
	if code := e.do(u, "PATCH", "/api/me", map[string]any{"settings_patch": map[string]any{"sound_processing": false, "skip_silences": true},
		"settings_at": time.Now().UnixMilli()}, &me); code != 200 || me.Settings["sound_processing"] != false || me.Settings["skip_silences"] != true {
		t.Fatalf("patch me: %d %+v", code, me.Settings)
	}
	if code := e.do(u, "PATCH", "/api/me", map[string]any{"settings_patch": map[string]any{"sound_processing": "on"}}, nil); code != 400 {
		t.Fatalf("a string accepted: %d", code)
	}
	if code := e.do(u, "GET", path, nil, &sh); code != 200 || sh.EffectiveSoundProcessing || !sh.EffectiveSkipSilences {
		t.Fatalf("effective after the defaults changed: %+v", sh.Subscription)
	}
	if code := e.do(u, "PATCH", path, map[string]any{"sound_processing": true}, &sh); code != 200 ||
		sh.SoundProcessing == nil || !*sh.SoundProcessing || !sh.EffectiveSoundProcessing || sh.SkipSilences != nil {
		t.Fatalf("show on: %d %+v", code, sh.Subscription)
	}
	if code := e.do(u, "PATCH", path, `{"sound_processing":null,"skip_silences":false}`, &sh); code != 200 ||
		sh.SoundProcessing != nil || sh.EffectiveSoundProcessing || sh.SkipSilences == nil || *sh.SkipSilences || sh.EffectiveSkipSilences {
		t.Fatalf("show null: %d %+v", code, sh.Subscription)
	}
	if code := e.do(u, "PATCH", path, `{"skip_silences":"yes"}`, nil); code != 400 {
		t.Fatalf("a string accepted: %d", code)
	}
	// The old audio field is still accepted (old native builds).
	if code := e.do(u, "PATCH", path, `{"audio":{"hum":"off"}}`, &sh); code != 200 || string(sh.Audio) != `{"hum":"off"}` {
		t.Fatalf("old audio: %d %s", code, sh.Audio)
	}
	time.Sleep(50 * time.Millisecond) // AudioChanged runs in a goroutine
	var shows int
	for _, id := range changed {
		if id == show {
			shows++
		}
	}
	if shows != 2 {
		t.Fatalf("AudioChanged for the show: %d times (%v), want 2 (the two sound_processing changes)", shows, changed)
	}
}

func TestAdminLegacyRenditions(t *testing.T) {
	e := newEnv(t)
	u, _ := e.st.CreateUser("u", false)
	e.api.LegacyRenditions = func() (string, []store.LegacyRendition, error) {
		return "dry-run", []store.LegacyRendition{{ID: 1, EpisodeID: 7, Key: "k1", Bytes: 100, Path: "/secret/path"}, {ID: 2, EpisodeID: 7, Key: "k2", Bytes: 50}}, nil
	}
	if code := e.do(u, "GET", "/api/admin/storage/legacy-renditions", nil, nil); code != 403 {
		t.Fatalf("non-admin: %d", code)
	}
	var out map[string]json.RawMessage
	if code := e.do(e.admin, "GET", "/api/admin/storage/legacy-renditions", nil, &out); code != 200 {
		t.Fatalf("admin: %d", code)
	}
	if string(out["mode"]) != `"dry-run"` || string(out["renditions"]) != "2" || string(out["episodes"]) != "1" ||
		string(out["bytes"]) != "150" || string(out["keep_hours"]) != "24" {
		t.Fatalf("summary: %v", out)
	}
	var items []map[string]any
	json.Unmarshal(out["items"], &items)
	if len(items) != 2 || items[0]["key"] != "k1" || items[0]["path"] != nil {
		t.Fatalf("items: %s", out["items"])
	}
}

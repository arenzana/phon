// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestVoiceSpans(t *testing.T) {
	segs := `[{"start":0,"end":2,"speaker_id":"s1"},{"start":2,"end":50,"speaker_id":"s1"},{"start":50,"end":80,"speaker_id":"s1"},
		{"start":80,"end":84,"speaker_id":"s2"},{"start":84,"end":90},{"start":90,"end":91.5,"speaker_id":"s3"}]`
	got := voiceSpans([]byte(segs))
	if len(got) != 2 || got["s3"] != nil {
		t.Fatalf("speakers: %v", got)
	}
	// s1: the 48 s turn whole, then 12 s of the 30 s one (60 s at most),
	// trimmed at the ends, in time order; the 2 s turn is too short.
	want := [][2]float64{{2.25, 49.75}, {50.25, 50.25 + 60 - 47.5}}
	if len(got["s1"]) != 2 || got["s1"][0] != want[0] || got["s1"][1] != want[1] {
		t.Fatalf("s1: %v, want %v", got["s1"], want)
	}
	if len(got["s2"]) != 1 || got["s2"][0] != [2]float64{80.25, 83.75} {
		t.Fatalf("s2: %v", got["s2"])
	}
}

func TestVoiceFile(t *testing.T) {
	audio := filepath.Join(t.TempDir(), "a.mp3")
	os.WriteFile(audio, []byte("not really audio"), 0o600)
	spans := map[string][][2]float64{"s1": {{1, 5}}}
	var gotSpans map[string][][2]float64
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/speakers" {
			w.WriteHeader(404)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		if f, _, err := r.FormFile("file"); err != nil {
			t.Errorf("no file: %v", err)
		} else {
			f.Close()
		}
		json.Unmarshal([]byte(r.FormValue("spans")), &gotSpans)
		w.Write([]byte(`{"model":"campplus-en-voxceleb","dim":3,"speakers":{"s1":{"embedding":[0.6,0.8,0],"seconds":4,"pieces":1},"s9":{"embedding":[1,0,0],"seconds":4}}}`))
	}))
	defer srv.Close()
	vs, err := voiceFile(context.Background(), srv.Client(), srv.URL+"/v1", "tok", audio, spans)
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tok" || len(gotSpans["s1"]) != 1 {
		t.Fatalf("request: %q %v", gotAuth, gotSpans)
	}
	if len(vs) != 1 || vs[0].Speaker != "s1" || vs[0].Model != "campplus-en-voxceleb" || vs[0].Seconds != 4 || vs[0].Embedding[1] != 0.8 {
		t.Fatalf("voices (a speaker not asked for is dropped): %+v", vs)
	}

	// An older Parakeet (404) or one without the model (501).
	for _, code := range []int{404, 501} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		if _, err := voiceFile(context.Background(), srv.Client(), srv.URL, "", audio, spans); !errors.Is(err, errNoVoiceModel) {
			t.Fatalf("HTTP %d: %v", code, err)
		}
		srv.Close()
	}
}

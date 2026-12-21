// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"phon/internal/store"
)

func TestDiarizeMissing(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	show, _, _ := st.EnsureShow("https://example.com/feed")
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "Connected", Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", EnclosureURL: "https://example.com/1.mp3", EnclosureType: "audio/mpeg"},
		{GUID: "2", Title: "Two", EnclosureURL: "https://example.com/2.mp3", EnclosureType: "audio/mpeg"},
	}})
	a, b := res.NewEpisodes[0], res.NewEpisodes[1]
	segs := []byte(`[{"start":0,"end":5,"text":"Hello."}]`)
	st.PutTranscript(a, store.TranscriptSTT, "parakeet", "en", segs)
	st.PutTranscript(b, store.TranscriptSTT, "parakeet", "en", segs)
	st.PutAsset(store.Asset{EpisodeID: a, Path: "/dev/null", Bytes: 1, SHA256: "x", Duration: 5})

	var out bytes.Buffer
	if err := diarizeCLI(st, []string{"--missing", "--dry-run"}, &out); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "reason: never tried  -> would queue") || !strings.Contains(s, "skipped: no audio copy") ||
		!strings.Contains(s, "2 transcripts without speaker labels (1 without audio); nothing queued") {
		t.Fatalf("dry run:\n%s", s)
	}
	if j, _ := st.Claim([]string{"ai.speakers"}); j != nil {
		t.Fatal("dry run queued a job")
	}
	out.Reset()
	if err := diarizeCLI(st, []string{"--missing"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "1 queued, 1 skipped") {
		t.Fatalf("run:\n%s", out.String())
	}
	if j, _ := st.Claim([]string{"ai.speakers"}); j == nil || !strings.Contains(string(j.Payload), `"episode":`) {
		t.Fatalf("job %+v", j)
	}
	if r := st.NoSpeakersReason(a); r != "queued" {
		t.Fatalf("reason %q", r)
	}
	t.Log("\n" + out.String())
}

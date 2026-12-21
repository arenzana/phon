// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestTranscripts(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	show, _, _ := st.EnsureShow("https://feeds.example/show?token=abc")
	res, err := st.ApplyFetch(show, ShowUpdate{Title: "S", Language: "es", Next: time.Now(), Episodes: []EpisodeUpdate{
		{GUID: "1", Title: "One", Description: "<p>notes</p>", PublishedAt: time.Now(), Duration: 90, Meta: map[string]any{"chapters": map[string]string{"url": "https://x.example/c.json"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	ep := res.NewEpisodes[0]

	if _, err := st.Transcript(ep, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty: %v", err)
	}
	if err := st.PutTranscript(ep, "other", "", "", []byte(`[]`)); err == nil {
		t.Fatal("unknown source accepted")
	}
	if err := st.PutTranscript(ep, TranscriptFeed, "vtt", "es", []byte(`not json`)); err == nil {
		t.Fatal("bad segments accepted")
	}
	if err := st.PutTranscript(ep, TranscriptSTT, "whisper", "es", []byte(`[{"start":0,"end":2.5,"text":"hola"}]`)); err != nil {
		t.Fatal(err)
	}
	if tr, err := st.Transcript(ep, ""); err != nil || tr.Source != "stt" || !tr.Timed || tr.Engine != "whisper" || tr.CreatedAt == 0 {
		t.Fatalf("stt only: %+v %v", tr, err)
	}
	if err := st.PutTranscript(ep, TranscriptFeed, "html", "es", []byte(`[{"start":0,"text":"todo el texto"}]`)); err != nil {
		t.Fatal(err)
	}
	// An untimed publisher file never hides a timed transcript.
	if tr, err := st.Transcript(ep, ""); err != nil || tr.Source != "stt" || !tr.Timed {
		t.Fatalf("timed preferred: %+v %v", tr, err)
	}
	if tr, err := st.Transcript(ep, TranscriptFeed); err != nil || tr.Source != "feed" || tr.Timed {
		t.Fatalf("feed by name: %+v %v", tr, err)
	}
	// replace, one row per source
	if err := st.PutTranscript(ep, TranscriptFeed, "srt", "en", []byte(`[{"start":4,"text":"a"}]`)); err != nil {
		t.Fatal(err)
	}
	tr, err := st.Transcript(ep, TranscriptFeed)
	if err != nil || tr.Engine != "srt" || tr.Language != "en" || !tr.Timed || string(tr.Segments) != `[{"start":4,"text":"a"}]` {
		t.Fatalf("replaced: %+v %v", tr, err)
	}
	var n int
	st.db.QueryRow(`SELECT count(*) FROM transcripts`).Scan(&n)
	if n != 2 {
		t.Fatalf("%d transcript rows", n)
	}
	if tr, err := st.Transcript(ep, TranscriptSTT); err != nil || tr.Source != "stt" {
		t.Fatalf("stt by name: %+v %v", tr, err)
	}
	if err := st.DeleteTranscript(ep, TranscriptFeed); err != nil {
		t.Fatal(err)
	}
	if tr, _ := st.Transcript(ep, ""); tr.Source != "stt" {
		t.Fatalf("after delete: %+v", tr)
	}

	d, err := st.EpisodeDetailSource(ep)
	if err != nil || d.ShowID != show || d.Notes != "<p>notes</p>" || d.Duration != 90 || d.Language != "es" || !d.Private ||
		string(d.Meta) != `{"chapters":{"url":"https://x.example/c.json"}}` {
		t.Fatalf("detail source: %+v %s %v", d, d.Meta, err)
	}
	if _, err := st.EpisodeDetailSource(ep + 100); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing episode: %v", err)
	}

	st.ReplaceChapters(ep, "feed", []NewChapter{{Title: "B", Start: 10, End: 90}, {Kind: "intro", Title: "A", Start: 0, End: 10}})
	st.ReplaceChapters(ep, "detected", []NewChapter{{Kind: "ad", Start: 3, End: 4}})
	cs, err := st.SourceChapters(ep, "feed")
	if err != nil || len(cs) != 2 || cs[0].Title != "A" || cs[0].Kind != "intro" || cs[1].Kind != "content" || cs[1].End != 90 {
		t.Fatalf("source chapters: %+v %v", cs, err)
	}
}

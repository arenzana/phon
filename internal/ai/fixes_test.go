// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"encoding/json"
	"strconv"
	"testing"

	"phon/internal/store"
)

func TestParseFixesOnlyFeedTerms(t *testing.T) {
	terms := []string{"Marco Arment", "iPhone", "Casey Liss"}
	got := ParseFixes(`{"chapters":[],"fixes":[
		{"heard":"Marco Arman","correct":"marco arment"},
		{"heard":"Kasey Lis","correct":"Casey Liss"},
		{"heard":"Tim Cock","correct":"Tim Cook"},
		{"heard":"iPhone","correct":"iPhone"},
		{"heard":"","correct":"iPhone"}]}`, terms)
	if len(got) != 2 || got[0].Correct != "Marco Arment" || got[1].Heard != "Kasey Lis" {
		t.Fatalf("%+v", got)
	}
}

func TestApplyFixesKeepsTimingsAndBoundaries(t *testing.T) {
	var segs []map[string]any
	json.Unmarshal([]byte(`[
	 {"start":0,"end":4,"speaker_id":"s1","text":"Hi, I'm Marco Arman. Marco Armanis no.","words":[
	  {"word":"Hi,","start":0,"end":0.3},{"word":"I'm","start":0.3,"end":0.5},
	  {"word":"Marco","start":0.5,"end":0.9},{"word":"Arman.","start":0.9,"end":1.4},
	  {"word":"Marco","start":1.5,"end":1.9},{"word":"Armanis","start":1.9,"end":2.5},{"word":"no.","start":2.5,"end":2.8}]},
	 {"start":4,"end":6,"text":"the eye phone","words":[
	  {"word":"the","start":4,"end":4.2},{"word":"eye","start":4.2,"end":4.5},{"word":"phone","start":4.5,"end":5}]}]`), &segs)
	used := applyFixes(segs, []Fix{{Heard: "Marco Arman", Correct: "Marco Arment"}, {Heard: "eye phone", Correct: "iPhone"}})
	if len(used) != 2 || used[0].Count != 1 || used[1].Count != 1 {
		t.Fatalf("used %+v", used)
	}
	if segs[0]["text"] != "Hi, I'm Marco Arment. Marco Armanis no." {
		t.Fatalf("text %q", segs[0]["text"])
	}
	ws := segs[0]["words"].([]any)
	if w := ws[3].(map[string]any); w["word"] != "Arment." || w["start"] != 0.9 || w["end"] != 1.4 {
		t.Fatalf("word %+v", w)
	}
	if segs[0]["speaker_id"] != "s1" {
		t.Fatal("extra fields lost")
	}
	ws = segs[1]["words"].([]any)
	if len(ws) != 2 {
		t.Fatalf("words %+v", ws)
	}
	if w := ws[1].(map[string]any); w["word"] != "iPhone" || w["start"] != 4.2 || w["end"] != 5.0 {
		t.Fatalf("merged word %+v", w)
	}
}

func TestFixesStoredAndUndone(t *testing.T) {
	e := newEdgeEnv(t)
	orig := `[{"start":0,"end":3,"text":"Thanks Ann Hoste.","words":[{"word":"Thanks","start":0,"end":1},{"word":"Ann","start":1,"end":2},{"word":"Hoste.","start":2,"end":3}]}]`
	if err := e.st.PutTranscript(e.ep, store.TranscriptSTT, "voz-0.7", "en", []byte(orig)); err != nil {
		t.Fatal(err)
	}
	before, _ := e.st.Transcript(e.ep, store.TranscriptSTT)
	e.m.saveFixes(e.ep, `{"chapters":[{"start_unit":0,"title":"x"}],"fixes":[{"heard":"Ann Hoste","correct":"Ann Host"}]}`, before.Source+":"+strconv.FormatInt(before.CreatedAt, 10))
	tr, _ := e.st.Transcript(e.ep, store.TranscriptSTT)
	var segs []Segment
	json.Unmarshal(tr.Segments, &segs)
	if segs[0].Text != "Thanks Ann Host." || len(tr.Fixes) != 1 || tr.CreatedAt != before.CreatedAt {
		t.Fatalf("fixed %+v %+v", segs[0], tr.Fixes)
	}
	// A publisher's transcript is never changed.
	e.m.saveFixes(e.ep, `{"fixes":[{"heard":"Thanks","correct":"Ann Host"}]}`, "feed:1")
	if err := e.st.UndoFixes(e.ep); err != nil {
		t.Fatal(err)
	}
	tr, _ = e.st.Transcript(e.ep, store.TranscriptSTT)
	if string(tr.Segments) != orig || len(tr.Fixes) != 0 {
		t.Fatalf("undone %s", tr.Segments)
	}
}

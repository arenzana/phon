// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"phon/internal/store"
)

type labelled struct {
	Start     float64 `json:"start"`
	End       float64 `json:"end"`
	Text      string  `json:"text"`
	SpeakerID string  `json:"speaker_id"`
	Extra     string  `json:"extra,omitempty"`
}

func words(segs []labelled) string {
	var all []string
	for _, s := range segs {
		all = append(all, strings.Fields(s.Text)...)
	}
	return strings.Join(all, " ")
}

func TestLabelFeedSegments(t *testing.T) {
	in := `[{"start":0,"end":10,"text":"Welcome to the show, everyone, it is good to be here.","extra":"kept"},
		{"start":10,"end":20,"text":"Thanks for having me. So what did you think of the new phone this week?"},
		{"start":20,"end":24,"text":"I liked it a lot, honestly"},
		{"start":24,"end":24,"text":"untimed"}]`
	// A hosts 0-14, B 14-20 (a clear turn inside segment 2), then A again
	// with a 0.5 s blip of B inside segment 3 (noise: no split).
	turns := []Turn{{0, 14, 7}, {14, 20, 3}, {20, 22, 7}, {22, 22.5, 3}, {22.5, 24, 7}}
	b, segs, err := labelFeedSegments([]byte(in), turns, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out, orig []labelled
	json.Unmarshal(b, &out)
	json.Unmarshal([]byte(in), &orig)
	if words(out) != words(orig) {
		t.Fatalf("publisher words changed:\n%s\n%s", words(out), words(orig))
	}
	if len(out) != 5 || len(segs) != 5 {
		t.Fatalf("want segment 2 split once: %+v", out)
	}
	if out[0].SpeakerID != "s1" || out[0].Extra != "kept" || out[0].Start != 0 || out[0].End != 10 {
		t.Fatalf("segment 1 %+v", out[0])
	}
	// Split at the sentence end nearest 14 s.
	if out[1].SpeakerID != "s1" || out[1].Text != "Thanks for having me." || out[2].SpeakerID != "s2" || !strings.HasPrefix(out[2].Text, "So what") {
		t.Fatalf("split %+v | %+v", out[1], out[2])
	}
	if out[1].Start != 10 || out[2].End != 20 || out[1].End != out[2].Start || out[1].End <= 10 || out[1].End >= 20 {
		t.Fatalf("split times %+v %+v", out[1], out[2])
	}
	if out[3].SpeakerID != "s1" || out[3].Text != "I liked it a lot, honestly" {
		t.Fatalf("noise split a segment: %+v", out[3])
	}
	if out[4].SpeakerID != "" || out[4].Text != "untimed" {
		t.Fatalf("an untimed segment got a speaker: %+v", out[4])
	}
}

func TestLabelFeedSegmentsUnclearTurnTakesMajority(t *testing.T) {
	// The turn change leaves B 1.5 s: too short to split; A has most.
	in := `[{"start":0,"end":6,"text":"one two three four five six seven eight"}]`
	b, _, _ := labelFeedSegments([]byte(in), []Turn{{0, 4.5, 1}, {4.5, 6, 2}}, nil)
	var out []labelled
	json.Unmarshal(b, &out)
	if len(out) != 1 || out[0].SpeakerID != "s1" || out[0].Text != "one two three four five six seven eight" {
		t.Fatalf("%+v", out)
	}
	// Too few words on one side: no split either.
	in = `[{"start":0,"end":8,"text":"Yes. And then we went home"}]`
	b, _, _ = labelFeedSegments([]byte(in), []Turn{{0, 3, 1}, {3, 8, 2}}, nil)
	out = nil
	json.Unmarshal(b, &out)
	if len(out) != 1 || out[0].SpeakerID != "s1" {
		t.Fatalf("%+v", out)
	}
}

func TestLabelFeedSegmentsShift(t *testing.T) {
	// The publisher's times leave out a 30 s ad Phon's copy has at 10 s.
	shift := func(x float64) float64 {
		if x >= 10 {
			return x + 30
		}
		return x
	}
	in := `[{"start":0,"end":10,"text":"Before the ad, me."},{"start":10,"end":20,"text":"After the ad, you."}]`
	turns := []Turn{{0, 10, 1}, {10, 40, 9}, {40, 50, 2}} // 9: the ad's voice
	b, _, _ := labelFeedSegments([]byte(in), turns, shift)
	var out []labelled
	json.Unmarshal(b, &out)
	if out[0].SpeakerID == out[1].SpeakerID || out[1].Start != 10 || out[1].End != 20 {
		t.Fatalf("shift ignored or times moved: %+v", out)
	}
}

// A timed publisher transcript (episode 15554's case: srt, no speakers) gets
// Who's labels through the usual speakers job, its text untouched; the same
// file fetched again keeps them; a new file drops them.
func TestFeedTranscriptGetsSpeakers(t *testing.T) {
	e := newEdgeEnv(t)
	e.m.Register()
	calls, url := fakeWho(t, []Turn{{0, 10, 4}, {10, 30, 2}, {30, 40, 4}})
	setWorkers(t, url, url)
	noteDevice(t, e.st, e.ep)
	if err := e.st.PutTranscript(e.ep, store.TranscriptFeed, "srt", "en", []byte(parakeetSegs)); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(job{Episode: e.ep})
	if err := e.m.runTranscribe(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	sj, err := e.st.Claim([]string{JobSpeakers})
	if err != nil || sj == nil {
		t.Fatalf("no speakers job for the publisher's transcript: %v %v", sj, err)
	}
	if err := e.m.runSpeakers(context.Background(), json.RawMessage(sj.Payload)); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("Who called %d times", calls.Load())
	}
	tr, _ := e.st.Transcript(e.ep, "")
	var after, before []labelled
	json.Unmarshal(tr.Segments, &after)
	json.Unmarshal([]byte(parakeetSegs), &before)
	if tr.Source != store.TranscriptFeed || len(after) != 3 {
		t.Fatalf("%s %+v", tr.Source, after)
	}
	for i := range after {
		if after[i].Text != before[i].Text || after[i].Start != before[i].Start || after[i].SpeakerID == "" {
			t.Fatalf("segment %d: %+v", i, after[i])
		}
	}
	if after[0].SpeakerID != after[2].SpeakerID || after[0].SpeakerID == after[1].SpeakerID {
		t.Fatalf("speakers %+v", after)
	}
	if n := e.st.TranscriptSpeakerNames(e.ep, store.TranscriptFeed)[after[0].SpeakerID]; n.Name != "Ann Host" {
		t.Fatalf("intro name %+v", n)
	}
	// What the listener sees: names, and naming a speaker works.
	sp := e.st.ResolveSpeakers(e.alice, &tr)
	if len(sp) != 2 {
		t.Fatalf("speakers %+v", sp)
	}
	other := after[1].SpeakerID
	d, _ := e.st.EpisodeDetailSource(e.ep)
	show := d.ShowID
	name := "Bea"
	if err := e.st.SetSpeaker(e.alice, show, e.ep, other, &name, nil); err != nil {
		t.Fatal(err)
	}
	tr, _ = e.st.Transcript(e.ep, "")
	e.st.ResolveSpeakers(e.alice, &tr)
	var shown []map[string]any
	json.Unmarshal(tr.Segments, &shown)
	if shown[1]["speaker"] != "Bea" || shown[0]["speaker"] != "Ann Host" {
		t.Fatalf("shown %+v", shown)
	}
	// Labelling again (phon ai relabel) starts from the publisher's file.
	cur, _ := e.st.RawTranscript(e.ep, store.TranscriptFeed)
	if err := e.m.applyFeedTurns(e.ep, cur.Segments, []Turn{{0, 40, 1}}); err != nil {
		t.Fatal(err)
	}
	if tr, _ := e.st.Transcript(e.ep, ""); strings.Count(string(tr.Segments), `"speaker_id":"s1"`) != 3 {
		t.Fatalf("relabel: %s", tr.Segments)
	}
	if b := e.st.FeedOriginal(e.ep); string(b) != parakeetSegs {
		t.Fatalf("original lost: %s", b)
	}
	// The details job stores the same file again: labels stay.
	if err := e.st.PutTranscript(e.ep, store.TranscriptFeed, "srt", "en", []byte(parakeetSegs)); err != nil {
		t.Fatal(err)
	}
	if tr, _ := e.st.Transcript(e.ep, ""); !strings.Contains(string(tr.Segments), `"speaker_id":"s`) {
		t.Fatal("the same publisher file dropped the labels")
	}
	if xs, _ := e.st.SpeakerlessTranscripts(); len(xs) != 0 {
		t.Fatalf("still speakerless %+v", xs)
	}
	// A new file from the publisher: unlabelled again.
	if err := e.st.PutTranscript(e.ep, store.TranscriptFeed, "srt", "en", []byte(`[{"start":0,"end":5,"text":"New."}]`)); err != nil {
		t.Fatal(err)
	}
	if tr, _ := e.st.Transcript(e.ep, ""); strings.Contains(string(tr.Segments), "speaker_id") {
		t.Fatal("a new publisher file kept old labels")
	}
}

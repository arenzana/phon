// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"encoding/json"
	"testing"

	"phon/internal/store"
)

func TestSpeakerAtPrefersShortestTurn(t *testing.T) {
	turns := []Turn{{0, 40, 0}, {8, 9.5, 1}}
	if s := speakerAt(5, turns); s != 0 {
		t.Errorf("5 s: %d", s)
	}
	if s := speakerAt(8.7, turns); s != 1 {
		t.Errorf("interjection: %d", s)
	}
	if s := speakerAt(40.5, turns); s != 0 {
		t.Errorf("just after: %d", s)
	}
	if s := speakerAt(60, turns); s != -1 {
		t.Errorf("far away: %d", s)
	}
}

func TestSpeakersFromDeviceAndWho(t *testing.T) {
	e := newEdgeEnv(t)
	a := asset(t, e.st, e.ep)
	e.register(t, e.alice, "mac-a", "0.7.0")
	e.m.edgeFirst(job{Episode: e.ep, Priority: PrioQueued}, a, "en")
	o, _ := e.st.EdgeOffers(e.alice, "mac-a")
	j, _, _ := e.st.LeaseEdgeJob(o[0].ID, e.alice, "mac-a", EdgeLeaseTTL)
	u := e.upload(j.Lease)
	// The app numbers speakers by first appearance from 0: here 1 speaks
	// first, so it becomes s1; 0 becomes s2.
	for i := range u.Payload.Words {
		sp := 1
		if i >= 500 && i < 1000 {
			sp = 0
		}
		u.Payload.Words[i].Sp = &sp
	}
	u.Payload.Words[3].W = "I'm"
	u.Payload.Words[4].W = "Ann."
	u.Payload.Speakers = &struct {
		Engine  string `json:"engine"`
		Version string `json:"version"`
		Count   int    `json:"count"`
	}{"who", "0.3.5", 2}
	if err := e.m.EdgeResult(e.alice, j.ID, u); err != nil {
		t.Fatal(err)
	}
	tr, _ := e.st.Transcript(e.ep, store.TranscriptSTT)
	var segs []edgeSegment
	json.Unmarshal(tr.Segments, &segs)
	seen := map[string]bool{}
	for i, s := range segs {
		if s.SpeakerID == "" {
			t.Fatalf("segment %d has no speaker", i)
		}
		for _, w := range s.Words {
			if (w.Start >= 200 && w.Start < 400) != (s.SpeakerID == "s2") {
				t.Fatalf("word at %.1f in %s: segments not split at the change", w.Start, s.SpeakerID)
			}
		}
		seen[s.SpeakerID] = true
	}
	if len(seen) != 2 {
		t.Fatalf("speakers %v", seen)
	}
	// "I'm Ann" and the feed's author is Ann Host.
	sp := e.st.ResolveSpeakers(e.alice, &tr)
	byID := map[string]store.TranscriptSpeaker{}
	for _, x := range sp {
		byID[x.ID] = x
	}
	if byID["s1"].Name != "Ann Host" || byID["s1"].By != "intro" || byID["s2"].Name != "Speaker 2" {
		t.Fatalf("names %+v", sp)
	}
}

func TestApplyWhoTurns(t *testing.T) {
	e := newEdgeEnv(t)
	segs := wordsToSegments(speech(0, 60, 150, "w"))
	b, _ := json.Marshal(segs)
	if err := e.st.PutTranscript(e.ep, store.TranscriptSTT, "voz-0.7", "en", b); err != nil {
		t.Fatal(err)
	}
	// Who numbers its own way: 3 first, then 7, who talks longer (40 s of
	// words against 20) and becomes s1 (numbered by talk time).
	if err := e.m.applyTurns(e.ep, b, []Turn{{0, 20, 3}, {20, 60, 7}, {60, 90, 7}}); err != nil {
		t.Fatal(err)
	}
	tr, _ := e.st.Transcript(e.ep, store.TranscriptSTT)
	var out []edgeSegment
	json.Unmarshal(tr.Segments, &out)
	if out[0].SpeakerID != "s2" || out[len(out)-1].SpeakerID != "s1" {
		t.Fatalf("first %s last %s", out[0].SpeakerID, out[len(out)-1].SpeakerID)
	}
	for _, s := range out {
		if s.Start < 20 && s.End > 20.5 {
			t.Fatalf("segment %.1f-%.1f spans the change", s.Start, s.End)
		}
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"strings"
	"testing"
)

func TestDropMinorSpeakers(t *testing.T) {
	turns := []Turn{{0, 500, 0}, {500, 990, 1}, {990, 995, 2}, {995, 1000, 0}}
	got := dropMinorSpeakers(turns, MinSpeakerShare)
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	for _, x := range got {
		if x.Speaker == 2 {
			t.Fatal("phantom speaker kept")
		}
	}
}

func TestSpeakerIDsByTalkTime(t *testing.T) {
	sp := func(i int) *int { return &i }
	words := []EdgeWord{{W: "hi", S: 0, E: 1, Sp: sp(5)}, {W: "a", S: 1, E: 5, Sp: sp(2)}, {W: "b", S: 5, E: 9, Sp: sp(2)}, {W: "c", S: 9, E: 10, Sp: sp(7)}}
	ids := speakerIDs(words)
	if ids[2] != "s1" || ids[5] != "s2" || ids[7] != "s3" {
		t.Fatalf("%v", ids)
	}
}

func TestUnitsSpeakersAndNames(t *testing.T) {
	segs := []Segment{{Start: 0, End: 6, Text: "Hey Casey, how are you", SpeakerID: "s2"},
		{Start: 6, End: 9, Text: "doing today?", SpeakerID: "s1"}}
	us := MakeUnits(segs)
	if len(us) != 1 || us[0].Speaker != "s2" || !strings.Contains(RenderUnitsSpeakers(us), "[u0 00:00 s2]") || strings.Contains(RenderUnits(us), "s2") {
		t.Fatalf("%+v %q", us, RenderUnitsSpeakers(us))
	}
	n := ParseSpeakerNames(`{"chapters":[],"speakers":{"s1":"Casey Liss","s2":"unknown","s3":"Marco","s9":"Ghost","s4":"Speaker 4"}}`,
		map[string]bool{"s1": true, "s2": true, "s3": true, "s4": true})
	if len(n) != 2 || n["s1"].Name != "Casey Liss" || n["s1"].By != "ai" || n["s3"].Name != "Marco" {
		t.Fatalf("%+v", n)
	}
	if !strings.Contains(speakersTask(nil, true), "lists no people") || !strings.Contains(speakersTask([]string{"A"}, false), "A") {
		t.Fatal("task")
	}
}

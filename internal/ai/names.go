// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"encoding/json"
	"fmt"
	"strings"

	"phon/internal/store"
)

// Speaker names from the chapters call (evaluation request 8). When
// our transcript has speaker labels, each unit carries its main speaker
// ("[u12 03:25 s2]") and the call also says who each speaker is. Answers
// are automatic names with By "ai": a name a speaker said themselves
// (intro) stays, and a listener's own names always win (ResolveSpeakers).
// Episodes with the publisher's chapters skip the chapters part and ask
// for the names only.

// speakersTask is added to the chapters task (or sent alone, namesOnly).
func speakersTask(people []string, namesOnly bool) string {
	var b strings.Builder
	if namesOnly {
		b.WriteString("Task: speaker names. ")
	} else {
		b.WriteString("\nAlso name the speakers. ")
	}
	b.WriteString(`Each transcript line ends its tag with the speaker id of whoever talks most in it (s1, s2, ...). For each speaker id, say who that person is, or "unknown".
`)
	if len(people) > 0 {
		fmt.Fprintf(&b, "- The show lists these people: %s. Pick from them when the transcript supports it (a speaker introduces themselves, is addressed by name, or is talked about in a way that identifies them). A guest not on the list may be named the same way.\n", strings.Join(people, "; "))
	} else {
		b.WriteString("- The show lists no people. Use only names that are clearly said in the transcript itself for that speaker: they introduce themselves, or the others address them by name right before or after they speak.\n")
	}
	b.WriteString(`- Give the name as said in the transcript, or the full name when the show's information above gives it. Never guess from what you know about the show.
- Two ids may be the same person (one voice split in two): name both.
`)
	if namesOnly {
		b.WriteString(`Return: {"speakers":{"s1":"Casey Liss","s2":"unknown"}}`)
	} else {
		b.WriteString(`Return the speakers next to the chapters: {"chapters":[...],"speakers":{"s1":"Casey Liss","s2":"unknown"}}`)
	}
	return b.String()
}

// ParseSpeakerNames reads the "speakers" of a reply, keeping known ids and
// real names.
func ParseSpeakerNames(text string, ids map[string]bool) map[string]store.SpeakerName {
	var v struct {
		Speakers map[string]string `json:"speakers"`
	}
	out := map[string]store.SpeakerName{}
	if json.Unmarshal([]byte(extractJSON(text)), &v) != nil {
		return out
	}
	for id, name := range v.Speakers {
		name = strings.TrimSpace(name)
		l := strings.ToLower(name)
		if !ids[id] || name == "" || len(name) > 60 || l == "unknown" || strings.HasPrefix(l, "speaker") || strings.ContainsAny(name, "{}[]\n") {
			continue
		}
		out[id] = store.SpeakerName{Name: name, By: "ai"}
	}
	return out
}

// unitSpeakers lists the speaker ids the units carry.
func unitSpeakers(us []Unit) map[string]bool {
	ids := map[string]bool{}
	for _, u := range us {
		if u.Speaker != "" {
			ids[u.Speaker] = true
		}
	}
	return ids
}

// saveSpeakerNames stores the names of a reply (our own transcript only):
// shared, or for owner only.
func (m *Manager) saveSpeakerNames(ep int64, text string, ids []string, owner int64) int {
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	names := ParseSpeakerNames(text, set)
	if len(names) == 0 {
		return 0
	}
	save := m.Store.AddAutoSpeakerNames
	if owner != 0 {
		save = func(ep int64, n map[string]store.SpeakerName) error { return m.Store.PutUserAutoSpeakers(owner, ep, n) }
	}
	if err := save(ep, names); err != nil {
		m.Log.Warn("ai: speaker names not stored", "episode", ep, "err", err)
		return 0
	}
	return len(names)
}

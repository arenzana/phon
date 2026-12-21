// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"phon/internal/store"
)

func TestShowSpeakers(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.st.CreateUser("alice", false)
	bob, _ := e.st.CreateUser("bob", false)
	show, _, _ := e.st.EnsureShow("https://example.com/feed")
	e.st.Subscribe(alice, show, false)
	e.st.Subscribe(bob, show, false)
	res, _ := e.st.ApplyFetch(show, store.ShowUpdate{Title: "Show", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/1.mp3", EnclosureType: "audio/mpeg"},
	}})
	ep := res.NewEpisodes[0]
	segs, _ := json.Marshal([]map[string]any{
		{"start": 0.0, "end": 10.0, "text": "Hello there.", "speaker_id": "s1"},
		{"start": 10.0, "end": 14.0, "text": "Hi.", "speaker_id": "s2"},
		{"start": 14.0, "end": 16.0, "text": "Yes.", "speaker_id": "s3"},
	})
	e.st.PutTranscript(ep, store.TranscriptSTT, "voz-0.7", "en", segs)
	path := "/api/shows/" + strconv.FormatInt(show, 10) + "/speakers"
	type tr struct {
		Segments []struct {
			SpeakerID string `json:"speaker_id"`
			Speaker   string `json:"speaker"`
		} `json:"segments"`
		Speakers []store.TranscriptSpeaker `json:"speakers"`
	}
	get := func(user int64) tr {
		var out tr
		if c := e.do(user, "GET", "/api/episodes/"+strconv.FormatInt(ep, 10)+"/transcript", nil, &out); c != 200 {
			t.Fatalf("transcript: %d", c)
		}
		return out
	}
	if g := get(alice); g.Segments[1].Speaker != "Speaker 2" || len(g.Speakers) != 3 {
		t.Fatalf("default names %+v", g)
	}
	epStr := strconv.FormatInt(ep, 10)
	if c := e.do(alice, "PUT", path, map[string]any{"episode_id": epStr, "speaker_id": "s1", "name": "Casey Liss"}, nil); c != 200 {
		t.Fatalf("rename: %d", c)
	}
	if c := e.do(alice, "PUT", path, map[string]any{"episode_id": ep, "speaker_id": "s3", "merge_into": "s1"}, nil); c != 200 {
		t.Fatalf("merge: %d", c)
	}
	g := get(alice)
	if g.Segments[0].Speaker != "Casey Liss" || g.Segments[2].SpeakerID != "s1" || g.Segments[2].Speaker != "Casey Liss" || len(g.Speakers) != 2 {
		t.Fatalf("after rename and merge %+v", g)
	}
	// Names are each person's own.
	if g := get(bob); g.Segments[0].Speaker != "Speaker 1" {
		t.Fatalf("bob sees %q", g.Segments[0].Speaker)
	}
	if c := e.do(alice, "PUT", path, map[string]any{"episode_id": ep, "speaker_id": "s1", "merge_into": "s3"}, nil); c != 400 {
		t.Fatalf("loop: %d", c)
	}
	var list struct {
		Speakers []store.ShowSpeaker `json:"speakers"`
	}
	if c := e.do(alice, "GET", path, nil, &list); c != 200 || len(list.Speakers) != 2 {
		t.Fatalf("list %d %+v", c, list)
	}
	// Unmerge and clear.
	e.do(alice, "PUT", path, map[string]any{"episode_id": ep, "speaker_id": "s3", "merge_into": ""}, nil)
	e.do(alice, "PUT", path, map[string]any{"episode_id": ep, "speaker_id": "s1", "name": ""}, nil)
	if g := get(alice); g.Segments[0].Speaker != "Speaker 1" || len(g.Speakers) != 3 {
		t.Fatalf("after clearing %+v", g)
	}
	other, _, _ := e.st.EnsureShow("https://example.com/other")
	e.st.Subscribe(alice, other, false)
	if c := e.do(alice, "PUT", "/api/shows/"+strconv.FormatInt(other, 10)+"/speakers", map[string]any{"episode_id": ep, "speaker_id": "s1", "name": "X"}, nil); c != 400 {
		t.Fatalf("episode of another show: %d", c)
	}
}

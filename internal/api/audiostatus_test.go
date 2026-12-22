// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"strconv"
	"testing"
	"time"

	"phon/internal/store"
)

// /audio/status passes background=1 on (a download ahead: the render is
// backlog) and drops the device for it, and the native marker as onDevice.
func TestAudioStatusFlags(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.st.CreateUser("alice", false)
	show, _, _ := e.st.EnsureShow("https://example.com/feed")
	e.st.Subscribe(alice, show, false)
	res, _ := e.st.ApplyFetch(show, store.ShowUpdate{Title: "Show", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/1.mp3", EnclosureType: "audio/mpeg"}}})
	ep := res.NewEpisodes[0]
	type call struct {
		onDevice, background bool
	}
	var got []call
	e.api.AudioStatus = func(_, _ int64, onDevice bool, _ string, background bool) (any, error) {
		got = append(got, call{onDevice, background})
		return map[string]string{"state": "preparing"}, nil
	}
	base := "/api/episodes/" + strconv.FormatInt(ep, 10) + "/audio/status"
	for _, q := range []string{"", "?background=1", "?effects=device", "?background=1&effects=device"} {
		if c := e.do(alice, "GET", base+q, nil, nil); c != 200 {
			t.Fatalf("%s: %d", q, c)
		}
	}
	want := []call{{false, false}, {false, true}, {true, false}, {true, true}}
	if len(got) != len(want) {
		t.Fatalf("calls %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("call %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

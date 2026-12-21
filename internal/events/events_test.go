// SPDX-License-Identifier: AGPL-3.0-or-later

package events

import "testing"

func TestAudioEvents(t *testing.T) {
	h := NewHub()
	a, stopA := h.Subscribe(1)
	defer stopA()
	b, stopB := h.Subscribe(2)
	defer stopB()

	h.NotifyAudio(1, Audio{EpisodeID: 7, State: "original"})
	h.NotifyAudio(1, Audio{EpisodeID: 7, State: "ready", Key: "k1"})
	select {
	case <-a.C:
	default:
		t.Fatal("no signal for user 1")
	}
	got := a.Audio()
	if len(got) != 2 || got[1].State != "ready" || got[1].Key != "k1" || got[0].EpisodeID != 7 {
		t.Fatalf("audio events: %+v", got)
	}
	if len(a.Audio()) != 0 {
		t.Fatal("events not cleared after reading")
	}
	select {
	case <-b.C:
		t.Fatal("user 2 signalled for user 1's audio")
	default:
	}
	// a device that never reads does not grow without bound
	for i := 0; i < 500; i++ {
		h.NotifyAudio(2, Audio{EpisodeID: int64(i), State: "ready"})
	}
	if n := len(b.Audio()); n != 100 {
		t.Fatalf("kept %d events, want 100", n)
	}
	// a plain change still signals
	h.Notify(2)
	select {
	case <-b.C:
	default:
		t.Fatal("no signal for a plain change")
	}
}

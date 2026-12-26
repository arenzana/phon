// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"errors"
	"testing"
	"time"
)

// voice makes a unit-ish test voice near axis i, nudged by d on axis j.
func voice(i, j int, d float32) []float32 {
	v := make([]float32, 8)
	v[i] = 1
	v[j] += d
	return v
}

type voiceEnv struct {
	st         *Store
	show       int64
	e1, e2, e3 int64
	user       int64
}

const twoSpeakers = `[{"start":0,"end":30,"text":"Welcome back.","speaker_id":"s1"},{"start":30,"end":50,"text":"Hello.","speaker_id":"s2"}]`

func newVoiceEnv(t *testing.T) voiceEnv {
	t.Helper()
	st := testStore(t)
	show, _, _ := st.EnsureShow("https://feeds.example/voices")
	now := time.Now()
	res, err := st.ApplyFetch(show, ShowUpdate{Title: "Show", Next: now, Episodes: []EpisodeUpdate{ep(1, now), ep(2, now.Add(-time.Hour)), ep(3, now.Add(-2*time.Hour))}})
	must(t, err)
	u, err := st.CreateUser("listener", false)
	must(t, err)
	e := voiceEnv{st: st, show: show, e1: res.NewEpisodes[0], e2: res.NewEpisodes[1], e3: res.NewEpisodes[2], user: u}
	for _, id := range []int64{e.e1, e.e2, e.e3} {
		must(t, st.PutTranscript(id, TranscriptSTT, "parakeet", "en", []byte(twoSpeakers)))
	}
	return e
}

func (e voiceEnv) voices(t *testing.T, ep int64, vs map[string][]float32) {
	t.Helper()
	var xs []EpisodeVoice
	for sp, v := range vs {
		xs = append(xs, EpisodeVoice{Speaker: sp, Model: "m", Embedding: v, Seconds: 30})
	}
	must(t, e.st.PutEpisodeVoices(ep, []byte(twoSpeakers), xs))
}

func (e voiceEnv) resolve(t *testing.T, ep int64) map[string]TranscriptSpeaker {
	t.Helper()
	tr, err := e.st.Transcript(ep, TranscriptSTT)
	must(t, err)
	out := map[string]TranscriptSpeaker{}
	for _, sp := range e.st.ResolveSpeakers(e.user, &tr) {
		out[sp.ID] = sp
	}
	return out
}

func (e voiceEnv) name(t *testing.T, ep int64, sp, name string) {
	t.Helper()
	must(t, e.st.SetSpeaker(e.user, e.show, ep, sp, &name, nil))
}

func TestVoiceMatching(t *testing.T) {
	e := newVoiceEnv(t)
	casey, marco := voice(0, 1, 0), voice(2, 3, 0)
	e.voices(t, e.e1, map[string][]float32{"s1": casey, "s2": marco})
	// In episode 2 the speakers come in the other order, as they may.
	e.voices(t, e.e2, map[string][]float32{"s1": voice(2, 3, 0.2), "s2": voice(0, 1, 0.3)})

	// Nothing learnt yet: default names.
	if got := e.resolve(t, e.e2); got["s2"].By != "default" {
		t.Fatalf("before naming: %+v", got)
	}
	e.name(t, e.e1, "s1", "Casey")
	vs, err := e.st.Voices(e.user, 0)
	must(t, err)
	if len(vs) != 1 || vs[0].Name != "Casey" || !vs[0].Ready || vs[0].Episodes != 1 || vs[0].ShowTitle != "Show" {
		t.Fatalf("learnt: %+v", vs)
	}
	got := e.resolve(t, e.e2)
	if got["s2"].Name != "Casey" || got["s2"].By != "voice" || got["s1"].By != "default" {
		t.Fatalf("by voice: %+v", got)
	}
	// The episode it was learnt from keeps the listener's own name.
	if got := e.resolve(t, e.e1); got["s1"].By != "you" {
		t.Fatalf("source episode: %+v", got)
	}

	// A second voice; each speaker gets its own.
	e.name(t, e.e1, "s2", "Marco")
	got = e.resolve(t, e.e2)
	if got["s1"].Name != "Marco" || got["s1"].By != "voice" || got["s2"].Name != "Casey" {
		t.Fatalf("two voices: %+v", got)
	}

	// The listener's correction wins, and teaches that voice too.
	e.name(t, e.e2, "s1", "John")
	got = e.resolve(t, e.e2)
	if got["s1"].Name != "John" || got["s1"].By != "you" {
		t.Fatalf("correction: %+v", got)
	}

	// Forgetting a voice stops matching by it; the names given stay.
	vs, _ = e.st.Voices(e.user, e.show)
	for _, v := range vs {
		if v.Name == "Casey" {
			_, err := e.st.ForgetVoice(e.user, v.ID)
			must(t, err)
		}
	}
	got = e.resolve(t, e.e2)
	if got["s2"].By != "default" {
		t.Fatalf("after forget: %+v", got)
	}
	if got := e.resolve(t, e.e1); got["s1"].Name != "Casey" || got["s1"].By != "you" {
		t.Fatalf("names stay: %+v", got)
	}
	if _, err := e.st.ForgetVoice(e.user+1, vs[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("someone else's voice: %v", err)
	}
}

func TestVoiceMatchRules(t *testing.T) {
	e := newVoiceEnv(t)
	casey, marco := voice(0, 1, 0), voice(2, 3, 0)
	e.voices(t, e.e1, map[string][]float32{"s1": casey, "s2": marco})
	e.name(t, e.e1, "s1", "Casey")

	// Not alike enough: no name.
	e.voices(t, e.e2, map[string][]float32{"s1": voice(4, 5, 0), "s2": voice(0, 6, 1.6)}) // cos ≈ 0.53
	if got := e.resolve(t, e.e2); got["s2"].By != "default" {
		t.Fatalf("below threshold: %+v", got)
	}

	// A name the speaker says wins over a voice match, and the voice's
	// name is not given to anyone else.
	e.voices(t, e.e3, map[string][]float32{"s1": voice(0, 1, 0.1), "s2": marco})
	must(t, e.st.PutSpeakers(e.e3, TranscriptSTT, nil, []byte(twoSpeakers), map[string]SpeakerName{"s1": {Name: "Jason", By: "intro"}}))
	e.voices(t, e.e3, map[string][]float32{"s1": voice(0, 1, 0.1), "s2": marco})
	if got := e.resolve(t, e.e3); got["s1"].Name != "Jason" || got["s1"].By != "intro" || got["s2"].By != "default" {
		t.Fatalf("intro wins: %+v", got)
	}
	// An automatic guess (ai) gives way to the voice, and does not keep
	// the same name on another speaker.
	must(t, e.st.PutSpeakers(e.e3, TranscriptSTT, nil, []byte(twoSpeakers), map[string]SpeakerName{"s1": {Name: "Mike", By: "ai"}, "s2": {Name: "Casey", By: "ai"}}))
	e.voices(t, e.e3, map[string][]float32{"s1": voice(0, 1, 0.1), "s2": marco})
	if got := e.resolve(t, e.e3); got["s1"].Name != "Casey" || got["s1"].By != "voice" || got["s2"].Name != "Speaker 2" {
		t.Fatalf("voice over ai: %+v", got)
	}

	// Two learnt voices too alike to tell apart: neither is given.
	e.name(t, e.e1, "s2", "Twin")
	must(t, e.st.PutEpisodeVoices(e.e1, []byte(twoSpeakers), []EpisodeVoice{
		{Speaker: "s1", Model: "m", Embedding: casey, Seconds: 30},
		{Speaker: "s2", Model: "m", Embedding: voice(0, 1, 0.05), Seconds: 30}}))
	if got := e.resolve(t, e.e3); got["s1"].By == "voice" {
		t.Fatalf("ambiguous: %+v", got)
	}
}

func TestVoicesLifecycle(t *testing.T) {
	e := newVoiceEnv(t)
	// Named before the episode had voice summaries: learnt when they come.
	e.name(t, e.e1, "s1", "Casey")
	vs, _ := e.st.Voices(e.user, 0)
	if len(vs) != 1 || vs[0].Ready {
		t.Fatalf("not ready yet: %+v", vs)
	}
	e.voices(t, e.e1, map[string][]float32{"s1": voice(0, 1, 0), "s2": voice(2, 3, 0)})
	if vs, _ = e.st.Voices(e.user, 0); !vs[0].Ready {
		t.Fatalf("ready: %+v", vs)
	}
	// Renaming moves the source; a voice left with none is gone.
	e.name(t, e.e1, "s1", "Casey Liss")
	if vs, _ = e.st.Voices(e.user, 0); len(vs) != 1 || vs[0].Name != "Casey Liss" {
		t.Fatalf("renamed: %+v", vs)
	}
	clear := ""
	must(t, e.st.SetSpeaker(e.user, e.show, e.e1, "s1", &clear, nil))
	if vs, _ = e.st.Voices(e.user, 0); len(vs) != 0 {
		t.Fatalf("unnamed: %+v", vs)
	}

	// Summaries for labels that changed meanwhile are refused.
	other := `[{"start":0,"end":50,"text":"Welcome back. Hello.","speaker_id":"s1"}]`
	if err := e.st.PutEpisodeVoices(e.e2, []byte(other), nil); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale labels: %v", err)
	}
	// Name fixes change words, not speakers: still the same labels.
	fixed := `[{"start":0,"end":30,"text":"Welcome back!","speaker_id":"s1"},{"start":30,"end":50,"text":"Hello.","speaker_id":"s2"}]`
	if !sameSpeakerLayout([]byte(twoSpeakers), []byte(fixed)) || sameSpeakerLayout([]byte(twoSpeakers), []byte(other)) {
		t.Fatal("sameSpeakerLayout")
	}
	// A new transcript or new labels drop the episode's summaries.
	if !e.st.HasEpisodeVoices(e.e1) {
		t.Fatal("summaries stored")
	}
	must(t, e.st.PutTranscript(e.e1, TranscriptSTT, "parakeet", "en", []byte(twoSpeakers))) // same segments: kept
	if !e.st.HasEpisodeVoices(e.e1) {
		t.Fatal("same transcript dropped the summaries")
	}
	must(t, e.st.PutTranscript(e.e1, TranscriptSTT, "parakeet", "en", []byte(other)))
	if e.st.HasEpisodeVoices(e.e1) {
		t.Fatal("new transcript kept old summaries")
	}
	e.voices(t, e.e2, map[string][]float32{"s1": voice(0, 1, 0)})
	must(t, e.st.PutSpeakers(e.e2, TranscriptSTT, nil, []byte(twoSpeakers), nil))
	if e.st.HasEpisodeVoices(e.e2) {
		t.Fatal("new labels kept old summaries")
	}
	if ids, err := e.st.VoicelessEpisodes(); err != nil || len(ids) != 0 {
		t.Fatalf("voiceless needs audio: %v %v", ids, err) // no assets in this test
	}

	// Deleted with the account.
	e.voices(t, e.e3, map[string][]float32{"s1": voice(0, 1, 0)})
	e.name(t, e.e3, "s1", "Casey")
	must(t, e.st.DeleteUser(e.user))
	var n int
	must(t, e.st.db.QueryRow(`SELECT count(*) FROM voices`).Scan(&n))
	if n != 0 {
		t.Fatalf("voices left after the account: %d", n)
	}
}

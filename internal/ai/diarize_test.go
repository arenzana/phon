// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"phon/internal/store"
)

// fakeWho is Voz with Who: /healthz and /v1/audio/diarization.
func fakeWho(t *testing.T, turns []Turn) (*atomic.Int32, string) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/audio/diarization") {
			calls.Add(1)
			r.ParseMultipartForm(1 << 20)
			if r.FormValue("device_id") == "" {
				http.Error(w, "no device", 400)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"turns": turns})
			return
		}
		w.Write([]byte(`{"ok":true,"busy":false}`))
	}))
	t.Cleanup(srv.Close)
	return &calls, srv.URL + "/v1"
}

// parakeetSegs is a transcript the way Parakeet made it before Voz was set
// up: segments, no words, no speakers.
const parakeetSegs = `[{"start":0,"end":10,"text":"Hello and welcome, I'm Ann."},{"start":10,"end":30,"text":"And I'm the other one, talking for longer."},{"start":30,"end":40,"text":"Back to me."}]`

func noteDevice(t *testing.T, st *store.Store, ep int64) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"device": "dev-1", "why": "primary"})
	st.SetKV("ai:device:"+itoa(ep), string(b))
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// The production bug: transcripts made before speaker labels existed were
// never labelled, and a later transcribe run went straight to the text
// roles. Now it queues the speakers job, and Who labels the segments
// without changing their text or times.
func TestOldTranscriptGetsSpeakers(t *testing.T) {
	e := newEdgeEnv(t)
	e.m.Register()
	calls, url := fakeWho(t, []Turn{{0, 10, 4}, {10, 30, 2}, {30, 40, 4}})
	setWorkers(t, url, url)
	noteDevice(t, e.st, e.ep)
	if err := e.st.PutTranscript(e.ep, store.TranscriptSTT, "parakeet", "en", []byte(parakeetSegs)); err != nil {
		t.Fatal(err)
	}
	if xs, _ := e.st.SpeakerlessTranscripts(); len(xs) != 1 || xs[0].Reason != store.SpeakersNotTried {
		t.Fatalf("speakerless %+v", xs)
	}
	payload, _ := json.Marshal(job{Episode: e.ep})
	if err := e.m.runTranscribe(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	sj, err := e.st.Claim([]string{JobSpeakers})
	if err != nil || sj == nil {
		t.Fatalf("no speakers job after transcribe found an unlabelled transcript: %v %v", sj, err)
	}
	if err := e.m.runSpeakers(context.Background(), json.RawMessage(sj.Payload)); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("Who called %d times", calls.Load())
	}
	tr, _ := e.st.Transcript(e.ep, store.TranscriptSTT)
	var before, after []edgeSegment
	json.Unmarshal([]byte(parakeetSegs), &before)
	json.Unmarshal(tr.Segments, &after)
	if len(after) != len(before) {
		t.Fatalf("segments %d, were %d", len(after), len(before))
	}
	for i := range after {
		if after[i].Text != before[i].Text || after[i].Start != before[i].Start || after[i].End != before[i].End || len(after[i].Words) != 0 {
			t.Fatalf("segment %d changed: %+v -> %+v", i, before[i], after[i])
		}
		if after[i].SpeakerID == "" {
			t.Fatalf("segment %d has no speaker", i)
		}
	}
	if after[0].SpeakerID != after[2].SpeakerID || after[0].SpeakerID == after[1].SpeakerID {
		t.Fatalf("speakers %s %s %s", after[0].SpeakerID, after[1].SpeakerID, after[2].SpeakerID)
	}
	// "I'm Ann" and the show's author is Ann Host.
	if n := e.st.TranscriptSpeakerNames(e.ep, store.TranscriptSTT)[after[0].SpeakerID]; n.Name != "Ann Host" || n.By != "intro" {
		t.Fatalf("name %+v", n)
	}
	if xs, _ := e.st.SpeakerlessTranscripts(); len(xs) != 0 {
		t.Fatalf("still speakerless %+v", xs)
	}
}

// Where Who cannot run, the reason is kept for the admin.
func TestNoSpeakersReasons(t *testing.T) {
	e := newEdgeEnv(t)
	e.m.Register()
	_, url := fakeWho(t, []Turn{{0, 40, 1}})
	if err := e.st.PutTranscript(e.ep, store.TranscriptSTT, "parakeet", "en", []byte(parakeetSegs)); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(job{Episode: e.ep})
	reason := func() string {
		_, rs, err := e.st.SpeakersSummary()
		if err != nil || len(rs) != 1 {
			t.Fatalf("reasons %v %v", rs, err)
		}
		return rs[0].Reason
	}

	// No Voz: Parakeet alone has no speakers.
	setWorkers(t, "", url)
	if err := e.m.runSpeakers(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if r := reason(); r != noSpeakersNoVoz {
		t.Fatalf("reason %q", r)
	}

	// Voz, but no device id to carry (nobody with a device follows the show).
	setWorkers(t, url, url)
	if err := e.m.runSpeakers(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if r := reason(); r != noSpeakersNoDevice {
		t.Fatalf("reason %q", r)
	}

	// Queued by the backfill, then labelled: the reason goes.
	if err := Diarize(e.st, e.ep); err != nil {
		t.Fatal(err)
	}
	if r := reason(); r != noSpeakersQueued {
		t.Fatalf("reason %q", r)
	}
	noteDevice(t, e.st, e.ep)
	if err := e.m.runSpeakers(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	if n, rs, _ := e.st.SpeakersSummary(); n != 0 || len(rs) != 0 {
		t.Fatalf("after labels: %d %v", n, rs)
	}
}

// After the backfill labels a transcript whose chapters were made already,
// the chapters call keeps the chapters and asks for the names only.
func TestLabelledLaterAsksNamesOnly(t *testing.T) {
	e := newEdgeEnv(t)
	e.m.Register()
	segs := `[{"start":0,"end":10,"text":"Hi.","speaker_id":"s1"},{"start":10,"end":20,"text":"Hello.","speaker_id":"s2"}]`
	if err := e.st.PutTranscript(e.ep, store.TranscriptSTT, "parakeet", "en", []byte(segs)); err != nil {
		t.Fatal(err)
	}
	in, _, p, ok, err := e.m.chaptersInput(e.ep)
	if err != nil || !ok || p.NamesOnly {
		t.Fatalf("fresh transcript: ok=%v names_only=%v err=%v", ok, p.NamesOnly, err)
	}
	e.st.SetKV(doneKey(RoleChapters, e.ep), in.stamp) // chapters made from this transcript
	_, task, p, ok, err := e.m.chaptersInput(e.ep)
	if err != nil || !ok || !p.NamesOnly || len(p.Speakers) != 2 || strings.Contains(task, "Task: chapters") {
		t.Fatalf("labelled later: ok=%v names_only=%v speakers=%v err=%v", ok, p.NamesOnly, p.Speakers, err)
	}
}

func TestSpeakerlessSelection(t *testing.T) {
	e := newEdgeEnv(t)
	e.m.Register()
	other := func(guid string) int64 {
		show, _, _ := e.st.EnsureShow("https://example.com/" + guid)
		res, _ := e.st.ApplyFetch(show, store.ShowUpdate{Title: "S" + guid, Episodes: []store.EpisodeUpdate{
			{GUID: guid, Title: guid, EnclosureURL: "https://example.com/" + guid + ".mp3", EnclosureType: "audio/mpeg"}}})
		return res.NewEpisodes[0]
	}
	labelled, feed, untimed, named, both := other("a"), other("b"), other("c"), other("d"), other("e")
	e.st.PutTranscript(e.ep, store.TranscriptSTT, "parakeet", "en", []byte(parakeetSegs))
	e.st.PutTranscript(labelled, store.TranscriptSTT, "voz", "en", []byte(`[{"start":0,"end":1,"text":"x","speaker_id":"s1"}]`))
	e.st.PutTranscript(feed, store.TranscriptFeed, "vtt", "en", []byte(parakeetSegs)) // timed publisher one: labelled too now
	e.st.PutTranscript(untimed, store.TranscriptSTT, "x", "en", []byte(`[{"text":"no times"}]`))
	e.st.PutTranscript(untimed, store.TranscriptFeed, "text", "en", []byte(`[{"text":"untimed feed"}]`))
	e.st.PutTranscript(named, store.TranscriptFeed, "vtt", "en", []byte(`[{"start":0,"end":5,"speaker":"Ann","text":"Hi."}]`))
	// Ours from before the publisher's turned up: the publisher's is labelled instead.
	e.st.PutTranscript(both, store.TranscriptSTT, "parakeet", "en", []byte(parakeetSegs))
	e.st.PutTranscript(both, store.TranscriptFeed, "srt", "en", []byte(`[{"start":0,"end":5,"text":"Hi."}]`))
	xs, err := e.st.SpeakerlessTranscripts()
	got := map[int64]string{}
	for _, x := range xs {
		got[x.EpisodeID] = x.Engine
	}
	if err != nil || len(xs) != 3 || got[e.ep] != "parakeet" || got[feed] != "vtt" || got[both] != "srt" {
		t.Fatalf("selection %+v %v", xs, err)
	}
}

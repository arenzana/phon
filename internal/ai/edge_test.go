// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"phon/internal/jobs"
	"phon/internal/store"
)

// speech makes n words evenly over [from, to).
func speech(from, to float64, n int, prefix string) []EdgeWord {
	ws := make([]EdgeWord, n)
	step := (to - from) / float64(n)
	for i := range ws {
		s := from + float64(i)*step
		ws[i] = EdgeWord{W: fmt.Sprintf("%s%d", prefix, i), S: s, E: s + step*0.8, C: 0.9}
	}
	return ws
}

func TestCheckWords(t *testing.T) {
	ok := speech(0, 600, 1500, "w") // 150 a minute
	if r := checkWords(ok, 600); r != "" {
		t.Fatalf("good transcript refused: %s", r)
	}
	if r := checkWords(speech(0, 600, 300, "w"), 600); r == "" {
		t.Error("30 words a minute accepted")
	}
	back := append([]EdgeWord{}, ok...)
	back[10].S, back[10].E = 1, 1.2
	if r := checkWords(back, 600); r == "" {
		t.Error("backwards timings accepted")
	}
	if r := checkWords(speech(0, 700, 1500, "w"), 600); r == "" {
		t.Error("words after the audio accepted")
	}
	// Two minutes of nothing in ten (20%) is far over 2%.
	gap := append(speech(0, 240, 600, "a"), speech(360, 600, 900, "b")...)
	if r := checkWords(gap, 600); r == "" {
		t.Error("long silence accepted")
	}
}

func TestAlignWords(t *testing.T) {
	// The server's copy: 600 s of speech. The device's fetch has a 60 s ad
	// inserted at 300 s, so everything after it is 60 s later.
	ref := speech(0, 600, 1500, "w")
	var dev []EdgeWord
	for _, w := range ref {
		if w.S >= 300 {
			w.S += 60
			w.E += 60
		}
		dev = append(dev, w)
		if len(dev) == 750 { // the ad's own words
			dev = append(dev, speech(300, 360, 150, "ad")...)
		}
	}
	out, ok := alignWords(dev, ref)
	if !ok {
		t.Fatal("not aligned")
	}
	byWord := map[string]EdgeWord{}
	for _, w := range out {
		byWord[w.W] = w
	}
	for _, w := range ref {
		got, ok := byWord[w.W]
		if !ok {
			t.Fatalf("%s dropped", w.W)
		}
		if d := got.S - w.S; d > 0.01 || d < -0.01 {
			t.Fatalf("%s at %.2f, want %.2f", w.W, got.S, w.S)
		}
	}
	ads := 0
	for _, w := range out {
		if len(w.W) > 2 && w.W[:2] == "ad" {
			ads++
		}
	}
	if ads > 30 { // within 10 s of the anchors on either side at most
		t.Errorf("%d words of the ad kept", ads)
	}
	if _, ok := alignWords(speech(0, 600, 1500, "x"), ref); ok {
		t.Error("unrelated transcripts aligned")
	}
}

type edgeEnv struct {
	st         *store.Store
	m          *Manager
	ep         int64
	alice, bob int64
	now        time.Time
	offers     []int64
}

func newEdgeEnv(t *testing.T) *edgeEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	// The server's speech workers are up (healthWorkers).
	healthWorkers(t)
	e := &edgeEnv{st: st, now: time.Now()}
	st.Now = func() time.Time { return e.now }
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.m = &Manager{Store: st, Jobs: jobs.New(st, log), Log: log}
	e.m.EdgeOffer = func(u, j int64) { e.offers = append(e.offers, u) }
	e.alice, _ = st.CreateUser("alice", false)
	e.bob, _ = st.CreateUser("bob", false)
	// Offers go to trusted users' devices only, and only their results are shared.
	st.SetUserAIFlags(e.alice, store.AIFlags{Trusted: true})
	st.SetUserAIFlags(e.bob, store.AIFlags{Trusted: true})
	show, _, _ := st.EnsureShow("https://example.com/private?token=x")
	st.Subscribe(e.alice, show, false)
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "Show", Author: "Ann Host", Language: "en-us", Next: e.now, Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: e.now, EnclosureURL: "https://example.com/1.mp3", EnclosureType: "audio/mpeg"},
	}})
	e.ep = res.NewEpisodes[0]
	st.PutAsset(store.Asset{EpisodeID: e.ep, Path: "/dev/null", Bytes: 1000, SHA256: "abcdef0123456789ff", ContentType: "audio/mpeg", Duration: 600})
	return e
}

func (e *edgeEnv) register(t *testing.T, user int64, device, version string) {
	t.Helper()
	err := e.st.PutEdgeDevice(user, store.EdgeDevice{Device: device, Class: "mac", UseForAnalysis: true,
		Engines: []store.EdgeEngine{{Job: "transcript", Engine: "voz", Version: version, Languages: []string{"en", "es"}}}})
	if err != nil {
		t.Fatal(err)
	}
}

func (e *edgeEnv) upload(lease string) EdgeUpload {
	var u EdgeUpload
	u.Lease, u.Engine, u.Version, u.DeviceClass, u.Language = lease, "voz", "0.7.0", "mac", "en"
	u.AudioSeconds, u.WallSeconds = 600, 2
	u.Payload.Words = speech(0, 600, 1500, "w")
	return u
}

func asset(t *testing.T, st *store.Store, ep int64) store.Asset {
	a, err := st.Asset(ep)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestEdgeOfferLeaseUpload(t *testing.T) {
	e := newEdgeEnv(t)
	a := asset(t, e.st, e.ep)

	// Nobody has a device: the server does it.
	if e.m.edgeFirst(job{Episode: e.ep, Priority: PrioNew}, a, "en") {
		t.Fatal("left to devices with none registered")
	}
	// Only Alice subscribes (a private feed): Bob's device never sees it.
	e.register(t, e.alice, "mac-a", "0.7.0")
	e.register(t, e.bob, "mac-b", "0.7.0")
	// Someone pressing play is never kept waiting.
	if e.m.edgeFirst(job{Episode: e.ep, Priority: PrioPlay}, a, "en") {
		t.Fatal("a played episode was left to devices")
	}
	if !e.m.edgeFirst(job{Episode: e.ep, Priority: PrioQueued}, a, "en") {
		t.Fatal("not offered to Alice's device")
	}
	if len(e.offers) != 1 || e.offers[0] != e.alice {
		t.Fatalf("offers pushed to %v", e.offers)
	}
	if o, _ := e.st.EdgeOffers(e.bob, "mac-b"); len(o) != 0 {
		t.Fatal("Bob's device was offered a private feed's episode")
	}
	offers, _ := e.st.EdgeOffers(e.alice, "mac-a")
	if len(offers) != 1 {
		t.Fatalf("%d offers for Alice", len(offers))
	}
	id := offers[0].ID
	if _, _, err := e.st.LeaseEdgeJob(id, e.bob, "mac-b", EdgeLeaseTTL); err == nil {
		t.Fatal("Bob leased it")
	}
	j, eng, err := e.st.LeaseEdgeJob(id, e.alice, "mac-a", EdgeLeaseTTL)
	if err != nil || eng.Engine != "voz" {
		t.Fatalf("lease: %v %+v", err, eng)
	}
	// A second device of Alice's cannot take it while the lease holds.
	e.register(t, e.alice, "iphone-a", "0.7.1")
	if _, _, err := e.st.LeaseEdgeJob(id, e.alice, "iphone-a", EdgeLeaseTTL); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second device: %v", err)
	}
	// A wrong lease is refused.
	if err := e.m.EdgeResult(e.alice, id, e.upload("nope")); !isEdge(err, 409) {
		t.Fatalf("wrong lease: %v", err)
	}
	if err := e.m.EdgeResult(e.alice, id, e.upload(j.Lease)); err != nil {
		t.Fatalf("upload: %v", err)
	}
	tr, err := e.st.Transcript(e.ep, store.TranscriptSTT)
	if err != nil || tr.Engine != "voz 0.7.0" || !tr.Timed {
		t.Fatalf("transcript: %v %+v", err, tr.Engine)
	}
	if n, _ := e.st.EdgeJobsThisMonth(); n != 1 {
		t.Fatalf("%d edge jobs this month", n)
	}
	// Done: a later transcription leaves it to the device's result.
	if !e.m.edgeFirst(job{Episode: e.ep, Priority: PrioNew}, a, "en") {
		t.Fatal("server would transcribe again")
	}
	if err := e.m.EdgeResult(e.alice, id, e.upload(j.Lease)); !isEdge(err, 409) {
		t.Fatalf("second upload: %v", err)
	}
}

func isEdge(err error, status int) bool {
	var ee *EdgeError
	return errors.As(err, &ee) && ee.Status == status
}

func TestEdgeRefusalAndDeadline(t *testing.T) {
	e := newEdgeEnv(t)
	a := asset(t, e.st, e.ep)
	e.register(t, e.alice, "mac-a", "0.7.0")
	e.m.edgeFirst(job{Episode: e.ep, Priority: PrioNew}, a, "en")
	offers, _ := e.st.EdgeOffers(e.alice, "mac-a")
	j, _, _ := e.st.LeaseEdgeJob(offers[0].ID, e.alice, "mac-a", EdgeLeaseTTL)

	// An engine version that is not accepted.
	u := e.upload(j.Lease)
	u.Version = "0.6.2"
	if err := e.m.EdgeResult(e.alice, j.ID, u); !isEdge(err, 422) {
		t.Fatalf("old engine: %v", err)
	}
	if got, _ := e.st.EdgeJob(j.ID); got.Status != "fallback" {
		t.Fatalf("after a 422 the job is %s", got.Status)
	}

	// A new offer, never taken: at the deadline the server does it.
	e2 := newEdgeEnv(t)
	e2.register(t, e2.alice, "mac-a", "0.7.0")
	e2.m.edgeFirst(job{Episode: e2.ep, Priority: PrioNew}, asset(t, e2.st, e2.ep), "en")
	e2.now = e2.now.Add(2*time.Hour + time.Minute)
	e2.m.EdgeSweep()
	if got, _ := e2.st.LatestEdgeJob(e2.ep, EdgeKind); got.Status != "fallback" || got.Reason != "deadline" {
		t.Fatalf("after the deadline: %s %s", got.Status, got.Reason)
	}
	if o, _ := e2.st.EdgeOffers(e2.alice, "mac-a"); len(o) != 0 {
		t.Fatal("still offered after the deadline")
	}

	// A stale copy: the server's file changed after the lease.
	e3 := newEdgeEnv(t)
	e3.register(t, e3.alice, "mac-a", "0.7.0")
	e3.m.edgeFirst(job{Episode: e3.ep, Priority: PrioNew}, asset(t, e3.st, e3.ep), "en")
	o3, _ := e3.st.EdgeOffers(e3.alice, "mac-a")
	j3, _, _ := e3.st.LeaseEdgeJob(o3[0].ID, e3.alice, "mac-a", EdgeLeaseTTL)
	e3.st.PutAsset(store.Asset{EpisodeID: e3.ep, Path: "/dev/null", Bytes: 1001, SHA256: "0000000000000000aa", ContentType: "audio/mpeg", Duration: 600})
	if err := e3.m.EdgeResult(e3.alice, j3.ID, e3.upload(j3.Lease)); !isEdge(err, 422) {
		t.Fatalf("stale copy: %v", err)
	}
}

func TestEdgeSwitches(t *testing.T) {
	e := newEdgeEnv(t)
	a := asset(t, e.st, e.ep)
	e.register(t, e.alice, "mac-a", "0.7.0")
	// The user turned it off.
	e.st.UpdateUser(e.alice, store.UserPatch{Settings: rawJSON(`{"use_device_analysis": false}`)})
	if e.m.edgeFirst(job{Episode: e.ep, Priority: PrioNew}, a, "en") {
		t.Fatal("offered with the user's switch off")
	}
	e.st.UpdateUser(e.alice, store.UserPatch{Settings: rawJSON(`{}`)})
	// The server switch.
	e.st.SetEdgeEnabled(false)
	if e.m.edgeFirst(job{Episode: e.ep, Priority: PrioNew}, a, "en") {
		t.Fatal("offered with the server switch off")
	}
	e.st.SetEdgeEnabled(true)
	// A suspended engine version gets nothing.
	e.st.SetEdgeRule("transcript", "voz", "0.7", "suspended")
	if e.m.edgeFirst(job{Episode: e.ep, Priority: PrioNew}, a, "en") {
		t.Fatal("offered for a suspended engine")
	}
	// Three failed spot checks in a row suspend it.
	e.st.SetEdgeRule("transcript", "voz", "0.7", "accepted")
	for i := 0; i < 3; i++ {
		e.st.EdgeSpotCheck("transcript", "voz", "0.7.3", false)
	}
	if e.st.EdgeAccepts("transcript", "voz", "0.7.3") {
		t.Fatal("still accepted after three failed spot checks")
	}
	// A show prepared in full is not left to devices.
	e.st.SetEdgeRule("transcript", "voz", "0.7", "accepted")
	al := store.PrepareAlways
	sh, _ := e.st.EpisodeFor(e.alice, e.ep)
	e.st.UpdateSubscription(e.alice, sh.ShowID, store.SubscriptionPatch{Prepare: &al})
	// An Always show is offered with the short deadline, then falls back.
	if !e.m.edgeFirst(job{Episode: e.ep, Priority: PrioNew}, a, "en") {
		t.Fatal("an Always show was not offered")
	}
	ej, _ := e.st.LatestEdgeJob(e.ep, EdgeKind)
	if d := time.Duration(ej.DeadlineAt-ej.CreatedAt) * time.Millisecond; d != 15*time.Minute {
		t.Fatalf("Always deadline %v", d)
	}
	e.now = e.now.Add(16 * time.Minute)
	e.m.EdgeSweep()
	if ej, _ = e.st.LatestEdgeJob(e.ep, EdgeKind); ej.Status != "fallback" {
		t.Fatalf("after 16 min the Always job is %s", ej.Status)
	}
}

func TestEdgeBecomesAlwaysAndPlay(t *testing.T) {
	e := newEdgeEnv(t)
	a := asset(t, e.st, e.ep)
	e.register(t, e.alice, "mac-a", "0.7.0")
	e.m.edgeFirst(job{Episode: e.ep, Priority: PrioQueued}, a, "en")
	ej, _ := e.st.LatestEdgeJob(e.ep, EdgeKind)
	if d := time.Duration(ej.DeadlineAt-ej.CreatedAt) * time.Millisecond; d != 2*time.Hour {
		t.Fatalf("queued deadline %v", d)
	}
	// The show turns Always while it is on offer: the wait shrinks.
	al := store.PrepareAlways
	sh, _ := e.st.EpisodeFor(e.alice, e.ep)
	e.st.UpdateSubscription(e.alice, sh.ShowID, store.SubscriptionPatch{Prepare: &al})
	if !e.m.edgeFirst(job{Episode: e.ep, Priority: PrioNew}, a, "en") {
		t.Fatal("withdrawn instead of shortened")
	}
	ej, _ = e.st.LatestEdgeJob(e.ep, EdgeKind)
	if d := time.Duration(ej.DeadlineAt-ej.CreatedAt) * time.Millisecond; d != 15*time.Minute {
		t.Fatalf("deadline after turning Always %v", d)
	}
	// Play: the server takes it at once.
	if e.m.edgeFirst(job{Episode: e.ep, Priority: PrioPlay}, a, "en") {
		t.Fatal("still left to devices after play")
	}
	if ej, _ = e.st.LatestEdgeJob(e.ep, EdgeKind); ej.Status != "fallback" || ej.Reason != "played" {
		t.Fatalf("after play: %s %s", ej.Status, ej.Reason)
	}
}

func TestWordDiff(t *testing.T) {
	ref := []string{"the", "cat", "sat", "on", "the", "mat"}
	if d := wordDiff(ref, []string{"The", "cat", "sat", "on", "the", "mat."}); d != 0 {
		t.Errorf("case and punctuation count: %.2f", d)
	}
	if d := wordDiff(ref, []string{"the", "dog", "sat", "the", "mat"}); d < 0.33 || d > 0.34 {
		t.Errorf("one substitution and one deletion of six: %.2f", d)
	}
}

func rawJSON(s string) *json.RawMessage {
	r := json.RawMessage(s)
	return &r
}

func TestAlignWordsServerAd(t *testing.T) {
	// Now the server's copy has a 60 s ad at 300 s that the device's fetch lacks.
	dev := speech(0, 600, 1500, "w")
	var ref []EdgeWord
	for _, w := range dev {
		if w.S >= 300 {
			w.S += 60
			w.E += 60
		}
		ref = append(ref, w)
		if len(ref) == 750 {
			ref = append(ref, speech(300, 360, 150, "ad")...)
		}
	}
	out, ok := alignWords(dev, ref)
	if !ok || len(out) != len(dev) {
		t.Fatalf("aligned %v, %d of %d words", ok, len(out), len(dev))
	}
	for i, w := range out {
		if d := w.S - ref[map[bool]int{true: i, false: i + 150}[i < 750]].S; d > 0.01 || d < -0.01 {
			t.Fatalf("%s at %.2f", w.W, w.S)
		}
	}
}

func TestEdgeReleaseAndSpokenLanguage(t *testing.T) {
	e := newEdgeEnv(t)
	a := asset(t, e.st, e.ep)
	e.register(t, e.alice, "mac-a", "0.7.0")
	e.m.edgeFirst(job{Episode: e.ep, Priority: PrioQueued}, a, "en")
	o, _ := e.st.EdgeOffers(e.alice, "mac-a")
	j, _, _ := e.st.LeaseEdgeJob(o[0].ID, e.alice, "mac-a", EdgeLeaseTTL)
	if err := e.m.EdgeRelease(e.alice, j.ID, "nope", "language ja"); !isEdge(err, 409) {
		t.Fatalf("wrong lease: %v", err)
	}
	if err := e.m.EdgeRelease(e.alice, j.ID, j.Lease, "language ja"); err != nil {
		t.Fatal(err)
	}
	if ej, _ := e.st.EdgeJob(j.ID); ej.Status != "fallback" || ej.Reason != "released: language ja" {
		t.Fatalf("job %+v", ej)
	}
	if c, _ := e.st.AIContextFor(e.ep); c.Language != "ja" {
		t.Fatalf("spoken language %q", c.Language)
	}
	if err := e.m.EdgeRelease(e.alice, j.ID, j.Lease, ""); !isEdge(err, 409) {
		t.Fatalf("twice: %v", err)
	}
}

func TestEdgeUploadEarLanguage(t *testing.T) {
	e := newEdgeEnv(t)
	a := asset(t, e.st, e.ep)
	e.register(t, e.alice, "mac-a", "0.7.0")
	e.m.edgeFirst(job{Episode: e.ep, Priority: PrioQueued}, a, "en")
	o, _ := e.st.EdgeOffers(e.alice, "mac-a")
	j, _, _ := e.st.LeaseEdgeJob(o[0].ID, e.alice, "mac-a", EdgeLeaseTTL)
	u := e.upload(j.Lease)
	u.Language = "en"
	u.SpokenLanguage = &struct {
		Engine     string  `json:"engine"`
		Version    string  `json:"version"`
		Language   string  `json:"language"`
		Confidence float64 `json:"confidence"`
		Reliable   bool    `json:"reliable"`
	}{"ear", "0.2.1", "de", 0.97, true}
	if err := e.m.EdgeResult(e.alice, j.ID, u); err != nil {
		t.Fatal(err)
	}
	tr, _ := e.st.Transcript(e.ep, store.TranscriptSTT)
	if c, _ := e.st.AIContextFor(e.ep); c.Language != "de" || tr.Language != "de" {
		t.Fatalf("language %q / %q", c.Language, tr.Language)
	}
}

// queuedJobs counts the queued jobs of each kind.
func queuedJobs(t *testing.T, st *store.Store) map[string]int {
	t.Helper()
	counts, _, err := st.JobOverview(100)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, c := range counts {
		if c.Status == "queued" {
			out[c.Kind] += c.Count
		}
	}
	return out
}

// A device transcript from a user who is not the admin, covered or trusted
// applies to them only and starts nothing that costs money; a trusted
// user's is shared as before.
func TestEdgeUntrustedIsPrivate(t *testing.T) {
	e := newEdgeEnv(t)
	e.m.Register()                              // handlers, so jobs queue (the runner never starts)
	carol, _ := e.st.CreateUser("carol", false) // not trusted
	show, _ := e.st.EpisodeFor(e.alice, e.ep)
	e.st.Subscribe(carol, show.ShowID, false)
	a := asset(t, e.st, e.ep)

	// Carol's device gets no offers.
	e.register(t, carol, "mac-c", "0.7.0")
	if devs, _ := e.st.EligibleEdgeDevices(e.ep, EdgeKind, "en"); len(devs) != 0 {
		t.Fatalf("an untrusted user's device is eligible: %+v", devs)
	}
	if e.m.edgeFirst(job{Episode: e.ep, Priority: PrioNew}, a, "en") {
		t.Fatal("left to an untrusted user's device")
	}

	// Her own upload is stored for her only.
	u := e.upload("")
	u.EpisodeID, u.ETag = e.ep, store.AssetETag(a)
	if err := e.m.EdgeSelfResult(carol, u); err != nil {
		t.Fatalf("private upload: %v", err)
	}
	if _, err := e.st.Transcript(e.ep, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("shared readers see the private transcript: %v", err)
	}
	if tr, err := e.st.TranscriptFor(carol, e.ep, ""); err != nil || !tr.Private || tr.Engine != "voz 0.7.0" {
		t.Fatalf("carol's own: %+v %v", tr, err)
	}
	if _, err := e.st.TranscriptFor(e.alice, e.ep, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("alice sees carol's transcript: %v", err)
	}
	if _, err := e.st.LatestEdgeJob(e.ep, EdgeKind); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a private upload made an edge job: %v", err)
	}
	if q := queuedJobs(t, e.st); len(q) != 0 {
		t.Fatalf("a private upload queued jobs: %v", q)
	}
	if _, ok, _ := e.m.textInput(e.ep); ok {
		t.Fatal("the AI jobs' input is the private transcript")
	}
	if e.m.ChaptersHint(e.alice, e.ep) != "" {
		t.Fatal("chapters hint from a private transcript")
	}

	// Trusted Alice's upload is shared and starts the jobs.
	u2 := e.upload("")
	u2.EpisodeID, u2.ETag = e.ep, store.AssetETag(a)
	if err := e.m.EdgeSelfResult(e.alice, u2); err != nil {
		t.Fatalf("shared upload: %v", err)
	}
	if tr, err := e.st.Transcript(e.ep, ""); err != nil || tr.Private {
		t.Fatalf("shared: %+v %v", tr, err)
	}
	if ej, err := e.st.LatestEdgeJob(e.ep, EdgeKind); err != nil || ej.Status != "done" {
		t.Fatalf("edge job: %+v %v", ej, err)
	}
	q := queuedJobs(t, e.st)
	if q[JobSponsors] != 1 || q[JobChapters] != 1 || q[JobEdgeCheck] != 1 || q[JobSpeakers] != 1 {
		t.Fatalf("a shared upload queued %v", q)
	}
	// The shared one wins for Carol too, and a later private upload is moot.
	if tr, _ := e.st.TranscriptFor(carol, e.ep, ""); tr.Private {
		t.Fatal("carol still gets her private transcript over the shared one")
	}
	if err := e.m.EdgeSelfResult(carol, u); !isEdge(err, 409) {
		t.Fatalf("private upload over a shared one: %v", err)
	}
}

// A device whose user lost their trust while it held a lease: the result
// is theirs only and the server does the shared transcript.
func TestEdgeLeaseTrustRevoked(t *testing.T) {
	e := newEdgeEnv(t)
	e.m.Register()
	a := asset(t, e.st, e.ep)
	e.register(t, e.alice, "mac-a", "0.7.0")
	e.m.edgeFirst(job{Episode: e.ep, Priority: PrioNew}, a, "en")
	offers, _ := e.st.EdgeOffers(e.alice, "mac-a")
	j, _, err := e.st.LeaseEdgeJob(offers[0].ID, e.alice, "mac-a", EdgeLeaseTTL)
	if err != nil {
		t.Fatal(err)
	}
	e.st.SetUserAIFlags(e.alice, store.AIFlags{})
	if err := e.m.EdgeResult(e.alice, j.ID, e.upload(j.Lease)); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if got, _ := e.st.EdgeJob(j.ID); got.Status != "fallback" {
		t.Fatalf("job is %s", got.Status)
	}
	if _, err := e.st.Transcript(e.ep, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("shared transcript from an untrusted device: %v", err)
	}
	if tr, err := e.st.TranscriptFor(e.alice, e.ep, ""); err != nil || !tr.Private {
		t.Fatalf("alice's own: %+v %v", tr, err)
	}
	q := queuedJobs(t, e.st)
	if q[JobTranscribe] != 1 || q[JobSponsors] != 0 || q[JobChapters] != 0 || q[JobEdgeCheck] != 0 || q[JobSpeakers] != 0 {
		t.Fatalf("queued %v", q)
	}
	if o, _ := e.st.EdgeOffers(e.alice, "mac-a"); len(o) != 0 {
		t.Fatal("offers to an untrusted user's device")
	}
}

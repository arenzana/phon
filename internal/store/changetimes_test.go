package store

import (
	"fmt"
	"testing"
	"time"
)

// changeTimesFixture: one user following one show with four episodes, a
// clock the test moves, and helpers.
type changeTimesFixture struct {
	s       *Store
	clock   *time.Time
	u, show int64
	eps     []int64
}

func newChangeTimes(t *testing.T) *changeTimesFixture {
	t.Helper()
	s := testStore(t)
	clock := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	u, _ := s.CreateUser("u", true)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	must(t, s.Subscribe(u, show, false))
	var ups []EpisodeUpdate
	for i := 1; i <= 4; i++ {
		ups = append(ups, ep(i, clock.Add(-time.Duration(i)*time.Hour)))
	}
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "Show", Episodes: ups, Next: clock})
	must(t, err)
	return &changeTimesFixture{s: s, clock: &clock, u: u, show: show, eps: res.NewEpisodes}
}

func (f *changeTimesFixture) ms(d time.Duration) int64 { return f.clock.Add(d).UnixMilli() }

func (f *changeTimesFixture) queue(t *testing.T) string {
	t.Helper()
	q, err := f.s.Queue(f.u)
	must(t, err)
	var ids []int64
	for _, e := range q {
		ids = append(ids, e.ID)
	}
	return fmt.Sprint(ids)
}

func TestStateChangeTimes(t *testing.T) {
	f := newChangeTimes(t)
	s, u, a := f.s, f.u, f.eps[0]
	state := func() string {
		e, err := s.EpisodeFor(u, a)
		must(t, err)
		return e.State
	}

	// Device B queues the episode now; device A's "played" from ten minutes
	// ago (made offline) arrives afterwards: ignored, no error.
	ok, err := s.SetStateAt(u, a, StateQueued, 0, f.ms(0))
	must(t, err)
	if !ok {
		t.Fatal("first change not applied")
	}
	ok, err = s.SetStateAt(u, a, StatePlayed, 0, f.ms(-10*time.Minute))
	must(t, err)
	if ok || state() != StateQueued {
		t.Fatalf("older played overwrote a newer queue: applied %v, state %s", ok, state())
	}

	// A newer "played" wins, and played_at is when it was played.
	*f.clock = f.clock.Add(time.Hour)
	ok, err = s.SetStateAt(u, a, StatePlayed, 0, f.ms(-time.Minute))
	must(t, err)
	e, _ := s.EpisodeFor(u, a)
	if !ok || e.State != StatePlayed || e.PlayedAt != f.ms(-time.Minute) {
		t.Fatalf("newer played: applied %v, %+v", ok, e)
	}

	// No time (the web, older apps) means now: it beats any earlier offline change.
	must(t, s.SetState(u, a, StateInbox, 0))
	if ok, _ = s.SetStateAt(u, a, StateDismissed, 0, f.ms(-time.Second)); ok || state() != StateInbox {
		t.Fatalf("offline change beat a later one without a time: %v %s", ok, state())
	}

	// A clock running ahead counts as now; it cannot lock the state.
	ok, _ = s.SetStateAt(u, a, StateQueued, 0, f.ms(24*time.Hour))
	if !ok {
		t.Fatal("future time rejected")
	}
	*f.clock = f.clock.Add(time.Second)
	if ok, _ = s.SetStateAt(u, a, StateInbox, 0, f.ms(0)); !ok {
		t.Fatal("a device clock running ahead locked the state")
	}

	// Errors stay errors.
	if _, err := s.SetStateAt(u, a, "nonsense", 0, 0); err == nil {
		t.Fatal("unknown state accepted")
	}
	other, _ := s.CreateUser("other", false)
	if _, err := s.SetStateAt(other, a, StatePlayed, 0, 0); err != ErrNotFound {
		t.Fatalf("stranger: %v", err)
	}
}

func TestQueueMoveChangeTimes(t *testing.T) {
	f := newChangeTimes(t)
	s, u := f.s, f.u
	a, b, c, d := f.eps[0], f.eps[1], f.eps[2], f.eps[3]
	for _, id := range []int64{a, b, c, d} {
		must(t, s.SetState(u, id, StateQueued, 0))
	}
	*f.clock = f.clock.Add(time.Hour)

	// Device B moves a after c now; device A's older move of a (first) is ignored.
	ok, err := s.MoveInQueueAt(u, a, c, d, f.ms(0))
	must(t, err)
	if !ok || f.queue(t) != fmt.Sprint([]int64{b, c, a, d}) {
		t.Fatalf("move: %v %s", ok, f.queue(t))
	}
	ok, err = s.MoveInQueueAt(u, a, 0, b, f.ms(-5*time.Minute))
	must(t, err)
	if ok || f.queue(t) != fmt.Sprint([]int64{b, c, a, d}) {
		t.Fatalf("older move applied: %v %s", ok, f.queue(t))
	}
	// A move older than the episode's arrival in the Queue is ignored too.
	*f.clock = f.clock.Add(time.Minute)
	must(t, s.SetState(u, d, StateDismissed, 0))
	must(t, s.SetState(u, d, StateQueued, 0))
	if ok, _ = s.MoveInQueueAt(u, d, 0, b, f.ms(-30*time.Second)); ok {
		t.Fatal("move from before the episode was queued again was applied")
	}

	// Another episode's move is not a conflict: b's offline move still applies.
	if ok, _ = s.MoveInQueueAt(u, b, a, d, f.ms(-30*time.Second)); !ok || f.queue(t) != fmt.Sprint([]int64{c, a, b, d}) {
		t.Fatalf("independent move: %v %s", ok, f.queue(t))
	}
}

func TestQueueMoveToleratesAChangedQueue(t *testing.T) {
	f := newChangeTimes(t)
	s, u := f.s, f.u
	a, b, c, d := f.eps[0], f.eps[1], f.eps[2], f.eps[3]
	for _, id := range []int64{a, b, c, d} {
		must(t, s.SetState(u, id, StateQueued, 0))
	}
	step := func() { *f.clock = f.clock.Add(time.Second) }

	// after was removed elsewhere: placed before the other neighbour.
	step()
	must(t, s.SetState(u, b, StatePlayed, 0))
	step()
	ok, err := s.MoveInQueueAt(u, d, b, c, f.ms(0))
	must(t, err)
	if !ok || f.queue(t) != fmt.Sprint([]int64{a, d, c}) {
		t.Fatalf("after gone, before kept: %v %s", ok, f.queue(t))
	}
	// both neighbours gone: the end.
	step()
	must(t, s.SetState(u, c, StateDismissed, 0))
	step()
	ok, err = s.MoveInQueueAt(u, a, b, c, f.ms(0))
	must(t, err)
	if !ok || f.queue(t) != fmt.Sprint([]int64{d, a}) {
		t.Fatalf("both gone: %v %s", ok, f.queue(t))
	}
	// only after named, and it is gone: the end (was a 404 before).
	step()
	must(t, s.SetState(u, b, StateQueued, 0)) // b back, at the end
	step()
	must(t, s.MoveInQueue(u, d, 99999))
	if f.queue(t) != fmt.Sprint([]int64{a, b, d}) {
		t.Fatalf("unknown after: %s", f.queue(t))
	}
	// before names the episode itself or an unknown one: ignored, still the end.
	step()
	if ok, _ = s.MoveInQueueAt(u, a, 99999, a, f.ms(0)); !ok || f.queue(t) != fmt.Sprint([]int64{b, d, a}) {
		t.Fatalf("self as before: %v %s", ok, f.queue(t))
	}
	// the moved episode left the Queue elsewhere: nothing happens, no error, not re-queued.
	step()
	must(t, s.SetState(u, a, StatePlayed, 0))
	step()
	ok, err = s.MoveInQueueAt(u, a, 0, b, f.ms(0))
	must(t, err)
	if e, _ := s.EpisodeFor(u, a); ok || e.State != StatePlayed || f.queue(t) != fmt.Sprint([]int64{b, d}) {
		t.Fatalf("moved a played episode: %v %s %s", ok, e.State, f.queue(t))
	}
	// the old call keeps its 404 for that case
	if err := s.MoveInQueue(u, a, 0); err != ErrNotFound {
		t.Fatalf("MoveInQueue of a non-queued episode: %v", err)
	}
	// many moves to the front keep the order (renumbering near zero)
	for i := 0; i < 70; i++ {
		step()
		must(t, s.MoveInQueue(u, d, 0))
		step()
		must(t, s.MoveInQueue(u, b, 0))
	}
	if f.queue(t) != fmt.Sprint([]int64{b, d}) {
		t.Fatalf("after many moves to the front: %s", f.queue(t))
	}
}

func TestShowSettingsChangeTimes(t *testing.T) {
	f := newChangeTimes(t)
	s, u, show := f.s, f.u, f.show
	yes, no := true, false
	get := func() Show {
		sh, err := s.SubscribedShow(u, show)
		must(t, err)
		return sh
	}

	// Device B turns notifications on now; device A's older change turns
	// them off and remember_skips off: notify stays on, remember_skips changes.
	ok, err := s.PatchSubscription(u, show, SubscriptionPatch{Notify: &yes, At: f.ms(0)})
	must(t, err)
	if !ok || !get().Notify {
		t.Fatal("notify not set")
	}
	ok, err = s.PatchSubscription(u, show, SubscriptionPatch{Notify: &no, RememberSkips: &no, At: f.ms(-time.Minute)})
	must(t, err)
	if sh := get(); !ok || !sh.Notify || sh.RememberSkips {
		t.Fatalf("per field: applied %v, %+v", ok, sh)
	}
	// Entirely older: nothing changes, no error.
	ok, err = s.PatchSubscription(u, show, SubscriptionPatch{Notify: &no, At: f.ms(-2 * time.Minute)})
	must(t, err)
	if ok || !get().Notify {
		t.Fatal("older patch applied")
	}
	// The old call (no time) is now and always applies.
	*f.clock = f.clock.Add(time.Second)
	must(t, s.UpdateSubscription(u, show, SubscriptionPatch{Notify: &no}))
	if get().Notify {
		t.Fatal("patch without a time not applied")
	}
	// Validation still runs; an unknown show is still not found.
	if _, err := s.PatchSubscription(u, show, SubscriptionPatch{SkipSilences: OptionalJSON{Set: true, Raw: []byte(`"x"`)}}); err == nil {
		t.Fatal("bad value accepted")
	}
	if _, err := s.PatchSubscription(u, 99999, SubscriptionPatch{Notify: &yes}); err != ErrNotFound {
		t.Fatalf("unknown show: %v", err)
	}
}

func TestChapterSkipChangeTimes(t *testing.T) {
	f := newChangeTimes(t)
	s, u, e1, e2 := f.s, f.u, f.eps[0], f.eps[1]
	must(t, s.ReplaceChapters(e1, "feed", []NewChapter{{Title: "Intro", Start: 0, End: 60}, {Title: "Sponsor", Start: 60, End: 120}}))
	must(t, s.ReplaceChapters(e2, "feed", []NewChapter{{Title: "Intro", Start: 0, End: 60}, {Title: "Sponsor", Start: 60, End: 120}}))
	skip := func(ep int64, title string) bool {
		cs, err := s.Chapters(u, ep)
		must(t, err)
		for _, c := range cs {
			if c.Title == title {
				return c.Skip
			}
		}
		t.Fatalf("no chapter %q", title)
		return false
	}
	cs, _ := s.Chapters(u, e1)
	sponsor := cs[1].ID

	// Device B skips the sponsor now (a rule for the show); device A's older
	// "keep" arrives later: ignored, the rule stays.
	ok, err := s.SetChapterSkipAt(u, sponsor, true, f.ms(0))
	must(t, err)
	if !ok || !skip(e1, "Sponsor") || !skip(e2, "Sponsor") {
		t.Fatal("skip not applied")
	}
	ok, err = s.SetChapterSkipAt(u, sponsor, false, f.ms(-time.Minute))
	must(t, err)
	if ok || !skip(e1, "Sponsor") || !skip(e2, "Sponsor") {
		t.Fatalf("older keep applied: %v", ok)
	}

	// An older choice on another chapter applies to that chapter, but does not
	// replace the newer show rule it would have written.
	cs2, _ := s.Chapters(u, e2)
	ok, err = s.SetChapterSkipAt(u, cs2[1].ID, false, f.ms(-time.Minute))
	must(t, err)
	if !ok || skip(e2, "Sponsor") || !skip(e1, "Sponsor") {
		t.Fatalf("older choice on another chapter: applied %v, e2 %v, e1 %v", ok, skip(e2, "Sponsor"), skip(e1, "Sponsor"))
	}
	rules, _ := s.SkipRules(u, f.show)
	if len(rules) != 1 || rules[0].Action != "skip" {
		t.Fatalf("rule replaced by an older choice: %+v", rules)
	}
	if _, err := s.SetChapterSkipAt(u, 99999, true, 0); err != ErrNotFound {
		t.Fatalf("unknown chapter: %v", err)
	}
}

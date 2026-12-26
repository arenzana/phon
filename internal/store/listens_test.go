// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"testing"
	"time"
)

func listenFixture(t *testing.T) (*Store, int64, []int64, int64) {
	t.Helper()
	s := testStore(t)
	u, _ := s.CreateUser("alice", false)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "Show", Episodes: []EpisodeUpdate{ep(1, time.Now()), ep(2, time.Now())}, Next: time.Now().Add(time.Hour)})
	must(t, err)
	must(t, s.Subscribe(u, show, false))
	return s, u, res.NewEpisodes, show
}

// at is 12:00 local (UTC+1) on day.
func spanAt(id string, episode int64, day string, listened, speed float64) ListenSpan {
	d, _ := time.Parse("2006-01-02", day)
	start := d.Add(11 * time.Hour).UnixMilli()
	return ListenSpan{ID: id, EpisodeID: episode, StartedAt: start, EndedAt: start + int64(listened*1000), TZOffsetMin: 60,
		ToS: listened * speed, ListenedS: listened, Speed: speed, Client: "web"}
}

func TestListensValidationAndDedupe(t *testing.T) {
	s, u, eps, _ := listenFixture(t)
	other, _ := s.CreateUser("bob", false)
	s.Now = func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) }
	ok := spanAt("a", eps[0], "2026-12-26", 60, 1)
	bad := func(f func(*ListenSpan)) ListenSpan {
		sp := spanAt("b", eps[0], "2026-12-26", 60, 1)
		f(&sp)
		return sp
	}
	r, err := s.AddListens(u, []ListenSpan{ok, ok,
		bad(func(sp *ListenSpan) { sp.ListenedS = 4 }),                                                       // under 5 s
		bad(func(sp *ListenSpan) { sp.ListenedS = 901 }),                                                     // over the cap
		bad(func(sp *ListenSpan) { sp.EndedAt = sp.StartedAt + 10_000 }),                                     // more than its wall time
		bad(func(sp *ListenSpan) { sp.ID = "has space" }),                                                    // id
		bad(func(sp *ListenSpan) { sp.Speed = 5 }),                                                           // speed
		bad(func(sp *ListenSpan) { sp.ToS = -1 }),                                                            // range
		bad(func(sp *ListenSpan) { sp.EpisodeID = 999999 }),                                                  // not visible
		bad(func(sp *ListenSpan) { sp.StartedAt -= 401 * 24 * 3600_000; sp.EndedAt -= 401 * 24 * 3600_000 }), // too old
	})
	must(t, err)
	if r.Stored != 1 || r.Duplicate != 1 || r.Skipped != 8 || !r.History {
		t.Fatalf("got %+v", r)
	}
	// Unknown client and output are stored as other; ids are per user.
	sp := spanAt("a", eps[0], "2026-12-26", 60, 1)
	must(t, s.Subscribe(other, mustShow(t, s, eps[0]), false))
	sp.Client, sp.Output = "fridge", "bluetooth"
	if r, _ := s.AddListens(other, []ListenSpan{sp}); r.Stored != 1 {
		t.Fatalf("same id for another user: %+v", r)
	}
	var client, output string
	must(t, s.db.QueryRow(`SELECT client, output FROM listen_spans WHERE user_id = ?`, other).Scan(&client, &output))
	if client != "other" || output != "other" {
		t.Fatalf("client %q output %q", client, output)
	}
}

func mustShow(t *testing.T, s *Store, episode int64) int64 {
	var show int64
	must(t, s.db.QueryRow(`SELECT show_id FROM episodes WHERE id = ?`, episode).Scan(&show))
	return show
}

func TestListensHistoryOff(t *testing.T) {
	s, u, eps, _ := listenFixture(t)
	p := json.RawMessage(`{"listening_history":false}`)
	must(t, s.UpdateUser(u, UserPatch{SettingsPatch: &p}))
	r, err := s.AddListens(u, []ListenSpan{spanAt("a", eps[0], time.Now().Format("2006-01-02"), 60, 1)})
	must(t, err)
	if r.Stored != 0 || r.Skipped != 1 || r.History {
		t.Fatalf("history off: %+v", r)
	}
	bad := json.RawMessage(`{"listening_history":"no"}`)
	if err := s.UpdateUser(u, UserPatch{SettingsPatch: &bad}); err == nil {
		t.Fatal("a non-boolean listening_history was accepted")
	}
	on := json.RawMessage(`{"listening_history":null}`)
	must(t, s.UpdateUser(u, UserPatch{SettingsPatch: &on}))
	if v, _ := s.ListeningHistoryOn(u); !v {
		t.Fatal("missing should mean on")
	}
}

func TestStats(t *testing.T) {
	s, u, eps, show := listenFixture(t)
	s.Now = func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) }
	a := spanAt("a", eps[0], "2026-12-24", 600, 1.5)
	a.SavedSilenceS, a.SavedSkipsS, a.SkippedChapters = 30, 90, 1
	b := spanAt("b", eps[0], "2026-12-25", 300, 1)
	b.Finished = true
	c := spanAt("c", eps[1], "2026-12-26", 120, 2)
	old := spanAt("d", eps[1], "2026-11-30", 60, 1)   // previous month, and a Monday-week earlier
	last := spanAt("e", eps[1], "2025-12-31", 100, 1) // last year
	s.Now = func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) }
	if r, err := s.AddListens(u, []ListenSpan{a, b, c, old, last}); err != nil || r.Stored != 5 {
		t.Fatalf("%+v %v", r, err)
	}

	st, err := s.Stats(u, "year", "2026-12-26")
	must(t, err)
	if st.From != "2026-01-01" || st.To != "2026-12-31" || st.Days != 360 || st.DaysListened != 4 {
		t.Fatalf("range: %+v", st)
	}
	if st.ListenedS != 1080 || st.PerDayS != 3 || st.PreviousListenedS != 100 {
		t.Fatalf("listened: %d per day %d prev %d", st.ListenedS, st.PerDayS, st.PreviousListenedS)
	}
	// a: speed 600*0.5 = 300, silence 30/1.5 = 20, skips 90/1.5 = 60; c: speed 120.
	if st.Saved != (StatsSaved{TotalS: 500, SpeedS: 420, SilenceS: 20, SkipsS: 60, SkippedChapters: 1}) {
		t.Fatalf("saved: %+v", st.Saved)
	}
	// (600*1.5 + 300 + 240 + 60) / 1080
	if st.AverageSpeed != 1.39 {
		t.Fatalf("speed %v", st.AverageSpeed)
	}
	if st.Finished != 1 || st.Started != 1 || st.Shows != 1 || st.ShowsNew != 0 {
		t.Fatalf("finished %d started %d shows %d new %d", st.Finished, st.Started, st.Shows, st.ShowsNew)
	}
	if st.FirstDay != "2025-12-31" || st.BusiestDay == nil || st.BusiestDay.Date != "2026-12-24" {
		t.Fatalf("first %q busiest %+v", st.FirstDay, st.BusiestDay)
	}
	if len(st.TopShows) != 1 || st.TopShows[0].ShowID != show || st.TopShows[0].Title != "Show" || st.TopShows[0].ListenedS != 1080 || st.TopShows[0].Finished != 1 {
		t.Fatalf("top: %+v", st.TopShows)
	}
	if st.Bars.Unit != "month" || len(st.Bars.Items) != 12 || st.Bars.Items[11].ListenedS != 1020 || st.Bars.Items[10].ListenedS != 60 {
		t.Fatalf("bars: %+v", st.Bars)
	}
	if st.Calendar.Year != 2026 || len(st.Calendar.Days) != 4 {
		t.Fatalf("calendar: %+v", st.Calendar)
	}
	if st.Streak != (StatsStreak{Current: 3, CurrentFrom: "2026-12-24", Longest: 3, LongestFrom: "2026-12-24"}) {
		t.Fatalf("streak: %+v", st.Streak)
	}

	wk, err := s.Stats(u, "week", "2026-12-26") // Mon 21 to Sun 27
	must(t, err)
	if wk.From != "2026-12-21" || wk.To != "2026-12-27" || wk.Days != 6 || wk.ListenedS != 1020 || wk.Bars.Unit != "day" || len(wk.Bars.Items) != 7 || wk.PreviousListenedS != 0 {
		t.Fatalf("week: %+v", wk)
	}
	mo, _ := s.Stats(u, "month", "2026-12-26")
	if mo.PreviousListenedS != 60 || len(mo.Bars.Items) != 31 {
		t.Fatalf("month: prev %d bars %d", mo.PreviousListenedS, len(mo.Bars.Items))
	}
	all, _ := s.Stats(u, "all", "2026-12-26")
	if all.From != "2025-12-31" || all.Days != 361 || all.ListenedS != 1180 || all.Bars.Unit != "year" || len(all.Bars.Items) != 2 || all.ShowsNew != 1 {
		t.Fatalf("all: %+v", all)
	}
	// Tomorrow with nothing yet keeps the streak; the day after breaks it.
	if st, _ := s.Stats(u, "week", "2026-12-27"); st.Streak.Current != 3 {
		t.Fatalf("streak tomorrow: %+v", st.Streak)
	}
	if st, _ := s.Stats(u, "week", "2026-12-28"); st.Streak.Current != 0 || st.Streak.Longest != 3 {
		t.Fatalf("streak broken: %+v", st.Streak)
	}
	if _, err := s.Stats(u, "decade", ""); err != ErrBadStatsQuery {
		t.Fatalf("bad range: %v", err)
	}
	if _, err := s.Stats(u, "week", "26/12/2026"); err != ErrBadStatsQuery {
		t.Fatalf("bad date: %v", err)
	}
	// Default date: today in the offset of the latest span.
	if st, _ := s.Stats(u, "", ""); st.Today != "2026-12-26" || st.Range != "year" {
		t.Fatalf("defaults: %q %q", st.Today, st.Range)
	}

	// Empty user.
	v, _ := s.CreateUser("vic", false)
	e, err := s.Stats(v, "all", "2026-12-26")
	must(t, err)
	if e.FirstDay != "" || e.Days != 0 || e.BusiestDay != nil || e.TopShows == nil || e.Calendar.Days == nil || e.AverageSpeed != 1 {
		t.Fatalf("empty: %+v", e)
	}

	// Delete wipes it all.
	must(t, s.DeleteListens(u))
	if st, _ := s.Stats(u, "all", "2026-12-26"); st.ListenedS != 0 || st.FirstDay != "" {
		t.Fatalf("after delete: %+v", st)
	}
}

func TestListenRetention(t *testing.T) {
	s, u, eps, _ := listenFixture(t)
	day := time.Now().UTC().Format("2006-01-02")
	if r, _ := s.AddListens(u, []ListenSpan{spanAt("a", eps[0], day, 60, 1)}); r.Stored != 1 {
		t.Fatal("not stored")
	}
	s.Now = func() time.Time { return time.Now().Add(401 * 24 * time.Hour) }
	must(t, s.PruneGrowth())
	var spans, days int
	must(t, s.db.QueryRow(`SELECT (SELECT count(*) FROM listen_spans), (SELECT count(*) FROM listen_days)`).Scan(&spans, &days))
	if spans != 0 || days != 1 {
		t.Fatalf("after 401 days: %d spans, %d days", spans, days)
	}
}

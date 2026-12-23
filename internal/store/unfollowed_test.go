// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"sort"
	"testing"
	"time"
)

func TestUnfollowedAudio(t *testing.T) {
	s := testStore(t)
	u, _ := s.CreateUser("u", true)
	demo, _ := s.CreateUser("demo", false)
	must(t, s.SetDemoUser(demo))
	gone, _, err := s.EnsureShow("https://gone.example.com/feed")
	must(t, err)
	kept, _, err := s.EnsureShow("https://kept.example.com/feed")
	must(t, err)
	demoShow, _, err := s.EnsureShow("https://demo.example.com/feed")
	must(t, err)
	must(t, s.Subscribe(u, gone, false))
	must(t, s.Subscribe(u, kept, false))
	now := time.Now()
	fetch := func(show int64, n int) []int64 {
		var eps []EpisodeUpdate
		for i := range n {
			eps = append(eps, ep(i+1, now.Add(-time.Duration(i)*time.Hour)))
		}
		res, err := s.ApplyFetch(show, ShowUpdate{Title: "Show", Episodes: eps, Next: now})
		must(t, err)
		return res.NewEpisodes
	}
	g := fetch(gone, 7)
	k := fetch(kept, 1)
	d := fetch(demoShow, 1)
	for _, id := range append(append(append([]int64{}, g...), k...), d...) {
		must(t, s.PutAsset(Asset{EpisodeID: id, Path: "/m/a", Bytes: 100, SHA256: "x", ContentType: "audio/mpeg", Duration: 60}))
	}
	must(t, s.PutRendition(Rendition{EpisodeID: g[0], Key: "k", Path: "/m/r", Bytes: 50, ContentType: "audio/mp4", Duration: 60, Settings: json.RawMessage(`{}`)}))

	// The protections, one episode each: Queue, a position (even finished),
	// a bookmark, a shared clip, the demo account.
	must(t, s.SetState(u, g[1], "queued", 0))
	_, err = s.SetPosition(u, g[2], 120, now.UnixMilli())
	must(t, err)
	must(t, s.SetState(u, g[2], "played", 0))
	_, err = s.AddBookmark(u, g[3], "b1", 30, "", now.UnixMilli())
	must(t, err)
	_, err = s.CreateShare(Share{Kind: "clip", ShowID: gone, EpisodeID: g[4], Start: 1, End: 20, Theme: "dark"})
	must(t, err)
	must(t, s.Subscribe(demo, demoShow, false))
	must(t, s.SetState(demo, d[0], "queued", 0))
	// Mid-reset the demo account may follow nothing; its rows alone keep the files.
	must(t, s.Unsubscribe(demo, demoShow))
	must(t, s.SetState(demo, d[0], "none", 0))

	must(t, s.Unsubscribe(u, gone))
	must(t, s.MarkUnfollowed())
	week := now.Add(store8Days)

	// Within the week, nothing goes.
	if got, _ := s.UnfollowedAudio(now.Add(-time.Hour), 100); len(got) != 0 {
		t.Fatalf("removed within the grace week: %+v", got)
	}
	got, err := s.UnfollowedAudio(week, 100)
	must(t, err)
	var ids []int64
	var bytes int64
	for _, a := range got {
		ids = append(ids, a.EpisodeID)
		bytes += a.Bytes
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	want := []int64{g[0], g[5], g[6]}
	if len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] || ids[2] != want[2] {
		t.Fatalf("would remove %v, want %v (queued %d, position %d, bookmark %d, share %d kept)", ids, want, g[1], g[2], g[3], g[4])
	}
	if bytes != 350 {
		t.Errorf("bytes = %d, want 350 (3 copies and a rendition)", bytes)
	}
	plan, err := s.UnfollowedPlan(week)
	must(t, err)
	if len(plan) != 1 || plan[0].ShowID != gone || plan[0].Episodes != 3 || plan[0].Bytes != 350 {
		t.Errorf("plan = %+v", plan)
	}

	// Following again stops it, and the week starts over next time.
	must(t, s.Subscribe(u, gone, false))
	must(t, s.MarkUnfollowed())
	if got, _ := s.UnfollowedAudio(week, 100); len(got) != 0 {
		t.Errorf("removed from a followed show: %+v", got)
	}

	// The unneeded clean-up honours bookmarks, shares and the demo account too.
	must(t, s.Unsubscribe(u, gone))
	un, err := s.UnusedAudio(week, 100)
	must(t, err)
	for _, a := range un {
		switch a.EpisodeID {
		case g[1], g[3], g[4], d[0]:
			t.Errorf("unneeded clean-up removes protected episode %d", a.EpisodeID)
		}
	}
}

const store8Days = 8 * 24 * time.Hour

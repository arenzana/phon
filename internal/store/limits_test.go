// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestLimitsUsageAndPeople(t *testing.T) {
	s := testStore(t)
	a, _ := s.CreateUser("a", false)
	b, _ := s.CreateUser("b", false)
	must(t, s.SetAIKey("anthropic", "sk-server-0123456789"))
	if keys, _ := s.AIKeys(); keys[0].Last4 != "6789" {
		t.Fatalf("last4: %+v", keys)
	}
	if l, err := s.Limits(); err != nil || !reflect.DeepEqual(l, Limits{}) {
		t.Fatalf("default limits: %+v %v", l, err)
	}
	must(t, s.SetLimits(Limits{AIMonthMicros: 10_000_000, UserAIMonthMicros: 2_000_000}))

	if _, err := s.AIAllowed(a, "sponsors"); err != nil {
		t.Fatalf("under the cap: %v", err)
	}
	// a reaches their own cap; b is unaffected
	must(t, s.RecordAIUsage(a, "anthropic", "sponsors", false, 1000, 2_000_000))
	if _, err := s.AIAllowed(a, "sponsors"); !errors.Is(err, ErrAIPaused) {
		t.Fatalf("a over their cap: %v", err)
	}
	if _, err := s.AIAllowed(b, "sponsors"); err != nil {
		t.Fatalf("b: %v", err)
	}
	// a per-user override lifts it
	must(t, s.SetUserLimits(a, -1, 0))
	if _, err := s.AIAllowed(a, "sponsors"); err != nil {
		t.Fatalf("a with no personal limit: %v", err)
	}
	must(t, s.SetUserLimits(a, -1, -1))
	// the server-wide cap pauses everyone on server keys, shared work included
	must(t, s.RecordAIUsage(0, "anthropic", "sponsors", false, 1, 8_000_000))
	for _, u := range []int64{b, 0} {
		if _, err := s.AIAllowed(u, "sponsors"); !errors.Is(err, ErrAIPaused) {
			t.Fatalf("user %d at the server cap: %v", u, err)
		}
	}
	if use, _ := s.AIUsageThisMonth(0); len(use) != 1 || use[0].CostMicros != 10_000_000 || use[0].Calls != 2 {
		t.Fatalf("server usage: %+v", use)
	}
	// a new month starts from zero
	real := s.Now
	s.Now = func() time.Time { return real().AddDate(0, 1, 3) }
	if _, err := s.AIAllowed(b, "sponsors"); err != nil {
		t.Fatalf("next month: %v", err)
	}
	s.Now = real

	// people across followed shows
	s1, _, _ := s.EnsureShow("https://one.example/feed")
	s2, _, _ := s.EnsureShow("https://two.example/feed")
	must(t, s.Subscribe(a, s1, true))
	now := time.Now()
	ep := func(guid, guest string) ShowUpdate {
		return ShowUpdate{Title: guid, Next: now, Episodes: []EpisodeUpdate{{GUID: guid, Title: guid, PublishedAt: now,
			People: []Person{{Name: "Host Person"}, {Name: guest, Role: "Guest"}}}}}
	}
	_, err := s.ApplyFetch(s1, ep("one", "Ada  Lovelace"))
	must(t, err)
	_, err = s.ApplyFetch(s2, ep("two", "ada lovelace"))
	must(t, err)
	if eps, err := s.PersonEpisodes(a, "Ada Lovelace", 20); err != nil || len(eps) != 1 || eps[0].Title != "one" {
		t.Fatalf("person episodes limited to followed shows: %+v %v", eps, err)
	}
	must(t, s.Subscribe(a, s2, true))
	if eps, _ := s.PersonEpisodes(a, "ADA LOVELACE", 20); len(eps) != 2 {
		t.Fatalf("person across shows: %d", len(eps))
	}
	// a changed item replaces its people
	up := ep("one", "Grace Hopper")
	up.Episodes[0].Title = "one, updated"
	_, err = s.ApplyFetch(s1, up)
	must(t, err)
	if eps, _ := s.PersonEpisodes(a, "Ada Lovelace", 20); len(eps) != 1 {
		t.Fatalf("stale person kept: %d", len(eps))
	}
}

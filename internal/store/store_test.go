// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "phon.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func ep(n int, at time.Time) EpisodeUpdate {
	return EpisodeUpdate{GUID: fmt.Sprintf("guid-%d", n), Title: fmt.Sprintf("Episode %d", n), PublishedAt: at,
		EnclosureURL: fmt.Sprintf("https://cdn.example/ep%d.mp3?token=secret", n), EnclosureType: "audio/mpeg", Duration: 3600}
}

func TestFeedURLIsEncryptedAndDeduplicated(t *testing.T) {
	s := testStore(t)
	const url = "https://Feeds.Example.com/show?token=SECRETTOKEN"
	id, created, err := s.EnsureShow(url)
	must(t, err)
	if !created {
		t.Fatal("first EnsureShow should create")
	}
	id2, created, err := s.EnsureShow(" https://feeds.example.com/show?token=SECRETTOKEN ")
	must(t, err)
	if created || id2 != id {
		t.Fatalf("same feed created twice: %d %d", id, id2)
	}
	f, err := s.ShowForFetch(id)
	must(t, err)
	if f.URL != "https://feeds.example.com/show?token=SECRETTOKEN" || f.Host != "feeds.example.com" || !f.FirstFetch {
		t.Fatalf("fetch state: %+v", f)
	}
	// nothing in the database file may contain the token in clear
	var n int
	must(t, s.db.QueryRow(`SELECT count(*) FROM shows WHERE cast(feed_url_enc AS TEXT) LIKE '%SECRET%' OR feed_key LIKE '%SECRET%' OR feed_host LIKE '%SECRET%'`).Scan(&n))
	if n != 0 {
		t.Fatal("token stored in clear")
	}
	var private bool
	must(t, s.db.QueryRow(`SELECT private FROM shows WHERE id = ?`, id).Scan(&private))
	if !private {
		t.Fatal("tokenised feed not marked private")
	}
}

func TestDelivery(t *testing.T) {
	s := testStore(t)
	clock := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	alice, _ := s.CreateUser("alice", true) // wants the newest episode on subscribing
	bob, _ := s.CreateUser("bob", false)    // imported by OPML: no seeding
	carol, _ := s.CreateUser("carol", false)
	show, _, err := s.EnsureShow("https://example.com/feed")
	must(t, err)
	must(t, s.Subscribe(alice, show, true))
	must(t, s.Subscribe(bob, show, false))

	// first fetch: 10 back-catalogue episodes
	day := 24 * time.Hour
	var eps []EpisodeUpdate
	for i := 1; i <= 10; i++ {
		eps = append(eps, ep(i, clock.Add(-time.Duration(11-i)*day)))
	}
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "Show", Episodes: eps, Next: clock.Add(time.Hour)})
	must(t, err)
	if len(res.NewEpisodes) != 10 || len(res.Delivered) != 1 || res.Delivered[0].UserID != alice {
		t.Fatalf("first fetch: %d new, delivered %+v", len(res.NewEpisodes), res.Delivered)
	}
	in, _ := s.Inbox(alice)
	if len(in) != 1 || in[0].Title != "Episode 10" {
		t.Fatalf("alice inbox: %+v", in)
	}
	if in, _ := s.Inbox(bob); len(in) != 0 {
		t.Fatalf("bob inbox should be empty: %+v", in)
	}

	// carol subscribes later with seeding: gets the newest straight away
	must(t, s.Subscribe(carol, show, true))
	if in, _ := s.Inbox(carol); len(in) != 1 || in[0].Title != "Episode 10" {
		t.Fatalf("carol inbox: %+v", in)
	}
	// bob sends this show straight to the Queue
	yes := true
	must(t, s.UpdateSubscription(bob, show, SubscriptionPatch{SendsToQueue: &yes}))

	// second fetch: one new episode, one old episode newly added to the feed, same ten again
	clock = clock.Add(day)
	eps = append(eps, ep(11, clock), ep(99, clock.Add(-400*day)))
	res, err = s.ApplyFetch(show, ShowUpdate{Title: "Show", Episodes: eps, Next: clock.Add(time.Hour)})
	must(t, err)
	if len(res.NewEpisodes) != 2 || len(res.Delivered) != 3 {
		t.Fatalf("second fetch: %d new, %d delivered", len(res.NewEpisodes), len(res.Delivered))
	}
	if in, _ := s.Inbox(alice); len(in) != 2 || in[0].Title != "Episode 11" {
		t.Fatalf("alice inbox after second fetch: %+v", in)
	}
	if q, _ := s.Queue(bob); len(q) != 1 || q[0].Title != "Episode 11" {
		t.Fatalf("bob queue: %+v", q)
	}
	// fetching the same feed again changes nothing
	res, err = s.ApplyFetch(show, ShowUpdate{Title: "Show", Episodes: eps, Next: clock.Add(time.Hour)})
	must(t, err)
	if len(res.NewEpisodes) != 0 || len(res.Delivered) != 0 {
		t.Fatalf("refetch delivered: %+v", res)
	}

	// a feed that reissues everything with new GUIDs cannot flood the Inbox
	clock = clock.Add(day)
	var flood []EpisodeUpdate
	for i := 0; i < 40; i++ {
		e := ep(1000+i, clock.Add(-time.Duration(i)*time.Minute))
		flood = append(flood, e)
	}
	res, err = s.ApplyFetch(show, ShowUpdate{Title: "Show", Episodes: flood, Next: clock.Add(time.Hour)})
	must(t, err)
	perUser := map[int64]int{}
	for _, d := range res.Delivered {
		perUser[d.UserID]++
	}
	if perUser[alice] != maxDeliverPerFetch {
		t.Fatalf("flood delivered %d to alice", perUser[alice])
	}
}

func TestTriageQueueAndPosition(t *testing.T) {
	s := testStore(t)
	clock := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	u, _ := s.CreateUser("u", true)
	other, _ := s.CreateUser("other", false)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	must(t, s.Subscribe(u, show, false))
	var eps []EpisodeUpdate
	for i := 1; i <= 4; i++ {
		eps = append(eps, ep(i, clock.Add(-time.Duration(i)*time.Hour)))
	}
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "Show", Episodes: eps, Next: clock})
	must(t, err)
	a, b, c, d := res.NewEpisodes[0], res.NewEpisodes[1], res.NewEpisodes[2], res.NewEpisodes[3]

	// someone who does not subscribe cannot touch the episode
	if err := s.SetState(other, a, StateQueued, 0); err != ErrNotFound {
		t.Fatalf("stranger queued an episode: %v", err)
	}

	for _, id := range []int64{a, b, c} {
		must(t, s.SetState(u, id, StateQueued, 0))
	}
	order := func() []int64 {
		q, err := s.Queue(u)
		must(t, err)
		var ids []int64
		for _, e := range q {
			ids = append(ids, e.ID)
		}
		return ids
	}
	if got := order(); fmt.Sprint(got) != fmt.Sprint([]int64{a, b, c}) {
		t.Fatalf("queue order %v", got)
	}
	must(t, s.MoveInQueue(u, c, 0)) // c first
	must(t, s.MoveInQueue(u, a, b)) // a after b
	if got := order(); fmt.Sprint(got) != fmt.Sprint([]int64{c, b, a}) {
		t.Fatalf("after moves %v", got)
	}
	// many moves into the same gap must keep working (renumbering)
	for i := 0; i < 80; i++ {
		must(t, s.MoveInQueue(u, a, c))
		must(t, s.MoveInQueue(u, b, c))
	}
	if got := order(); fmt.Sprint(got) != fmt.Sprint([]int64{c, b, a}) {
		t.Fatalf("after many moves %v", got)
	}

	// snooze and wake
	if err := s.SetState(u, d, StateSnoozed, clock.Add(-time.Minute).UnixMilli()); err == nil {
		t.Fatal("snooze in the past accepted")
	}
	must(t, s.SetState(u, d, StateSnoozed, clock.Add(2*time.Hour).UnixMilli()))
	if users, _ := s.WakeSnoozed(); len(users) != 0 {
		t.Fatal("woke early")
	}
	clock = clock.Add(3 * time.Hour)
	users, err := s.WakeSnoozed()
	must(t, err)
	if in, _ := s.Inbox(u); len(users) != 1 || len(in) != 1 || in[0].ID != d {
		t.Fatalf("wake: users %v inbox %+v", users, in)
	}

	// position: the newest device report wins, whatever order they arrive in
	t0 := clock.UnixMilli()
	ok, err := s.SetPosition(u, a, 600, t0)
	must(t, err)
	if !ok {
		t.Fatal("first position rejected")
	}
	if ok, _ = s.SetPosition(u, a, 120, t0-60_000); ok {
		t.Fatal("older position overwrote newer")
	}
	e, err := s.EpisodeFor(u, a)
	must(t, err)
	if e.Position != 600 || e.State != StateQueued {
		t.Fatalf("episode: %+v", e)
	}

	// sync: only what changed since the cursor
	all, err := s.Sync(u, 0)
	must(t, err)
	if len(all.Episodes) != 4 || len(all.ShowIDs) != 1 {
		t.Fatalf("full sync: %d episodes, shows %v", len(all.Episodes), all.ShowIDs)
	}
	must(t, s.SetState(u, b, StatePlayed, 0))
	delta, err := s.Sync(u, all.Seq)
	must(t, err)
	if len(delta.Episodes) != 1 || delta.Episodes[0].ID != b || delta.Episodes[0].State != StatePlayed || delta.Seq <= all.Seq {
		t.Fatalf("delta: %+v", delta)
	}

	// unsubscribing clears the Inbox entries but keeps the Queue
	must(t, s.Unsubscribe(u, show))
	if in, _ := s.Inbox(u); len(in) != 0 {
		t.Fatalf("inbox after unsubscribe: %+v", in)
	}
	if got := order(); len(got) != 2 {
		t.Fatalf("queue after unsubscribe: %v", got)
	}
}

func TestSkipRules(t *testing.T) {
	s := testStore(t)
	u, _ := s.CreateUser("u", true)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	must(t, s.Subscribe(u, show, false))
	now := time.Now()
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "Show", Episodes: []EpisodeUpdate{ep(1, now.Add(-time.Hour)), ep(2, now)}, Next: now})
	must(t, err)
	e1, e2 := res.NewEpisodes[0], res.NewEpisodes[1]
	chapters := func(prefix string) []NewChapter {
		return []NewChapter{
			{Title: "Intro", Start: 0, End: 60},
			{Title: prefix + " Main topic", Start: 60, End: 600},
			{Title: "Sponsor #1", Start: 600, End: 700},
			{Title: "Outro", Start: 700, End: 800},
		}
	}
	must(t, s.ReplaceChapters(e1, "feed", chapters("First")))
	must(t, s.ReplaceChapters(e2, "feed", chapters("Second")))
	must(t, s.ReplaceChapters(e2, "detected", []NewChapter{{Kind: "ad", Title: "Ad", Start: 300, End: 330, Confidence: 0.9}}))
	must(t, s.ReplaceChapters(e2, "generated", []NewChapter{{Title: "Generated", Start: 0, End: 800}}))

	skips := func(ep int64) map[string]bool {
		cs, err := s.Chapters(u, ep)
		must(t, err)
		m := map[string]bool{}
		for _, c := range cs {
			m[c.Title] = c.Skip
		}
		return m
	}
	// defaults: content plays, detected ads are skipped, generated chapters hidden behind the feed's
	got := skips(e2)
	if len(got) != 5 || got["Sponsor #1"] || !got["Ad"] || got["Intro"] {
		t.Fatalf("defaults: %v", got)
	}

	// untick "Sponsor #1" in episode 1: remembered for the show by title, numbers ignored
	cs, _ := s.Chapters(u, e1)
	must(t, s.SetChapterSkip(u, cs[2].ID, true))
	if got := skips(e2); !got["Sponsor #1"] || got["Second Main topic"] {
		t.Fatalf("rule not applied to the other episode: %v", got)
	}
	// re-enable the ad in episode 2: a kind rule, and the choice on that chapter
	cs2, _ := s.Chapters(u, e2)
	for _, c := range cs2 {
		if c.Kind == "ad" {
			must(t, s.SetChapterSkip(u, c.ID, false))
		}
	}
	if got := skips(e2); got["Ad"] {
		t.Fatalf("ad still skipped: %v", got)
	}
	rules, err := s.SkipRules(u, show)
	must(t, err)
	if len(rules) != 2 {
		t.Fatalf("rules: %+v", rules)
	}

	// with remembering off, a choice stays on its episode
	off := false
	must(t, s.UpdateSubscription(u, show, SubscriptionPatch{RememberSkips: &off}))
	must(t, s.SetChapterSkip(u, cs[0].ID, true)) // Intro in episode 1
	if skips(e2)["Intro"] || !skips(e1)["Intro"] {
		t.Fatal("choice leaked to another episode with remembering off")
	}
	// withdrawing a rule restores the default
	must(t, s.SetSkipRule(u, show, "title", "Sponsor #1", "none"))
	if skips(e2)["Sponsor #1"] {
		t.Fatal("withdrawn rule still applied")
	}
}

func TestJobs(t *testing.T) {
	s := testStore(t)
	clock := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	must(t, s.Enqueue("render", map[string]int{"episode": 1}, JobOptions{Dedupe: "render:1"}))
	must(t, s.Enqueue("render", map[string]int{"episode": 2}, JobOptions{Dedupe: "render:2"}))
	must(t, s.Enqueue("transcribe", map[string]int{"episode": 1}, JobOptions{}))
	// queueing episode 2 again with a higher priority promotes the existing job instead of duplicating it
	must(t, s.Enqueue("render", map[string]int{"episode": 2}, JobOptions{Dedupe: "render:2", Priority: 10}))
	// RaiseOnly raises an unfinished job but never adds one
	must(t, s.Enqueue("render", map[string]int{"episode": 9}, JobOptions{Dedupe: "render:9", Priority: 80, RaiseOnly: true}))
	must(t, s.Enqueue("render", map[string]int{"episode": 1}, JobOptions{Dedupe: "render:1", Priority: 5, RaiseOnly: true}))
	var n int
	s.db.QueryRow(`SELECT count(*) FROM jobs`).Scan(&n)
	if n != 3 {
		t.Fatalf("%d jobs", n)
	}
	var p1 int
	s.db.QueryRow(`SELECT priority FROM jobs WHERE dedupe = 'render:1'`).Scan(&p1)
	if p1 != 5 {
		t.Fatalf("RaiseOnly did not raise: %d", p1)
	}
	j, err := s.Claim([]string{"render"})
	must(t, err)
	if j == nil || string(j.Payload) != `{"episode":2}` {
		t.Fatalf("claimed %+v", j)
	}
	// failing retries later, until attempts run out
	must(t, s.Fail(j.ID, "boom", clock.Add(time.Minute)))
	j2, _ := s.Claim([]string{"render"})
	if j2 == nil || string(j2.Payload) != `{"episode":1}` {
		t.Fatalf("claimed %+v", j2)
	}
	must(t, s.Done(j2.ID))
	if j3, _ := s.Claim([]string{"render"}); j3 != nil {
		t.Fatalf("retry claimed too early: %+v", j3)
	}
	clock = clock.Add(2 * time.Minute)
	j3, _ := s.Claim([]string{"render"})
	if j3 == nil || j3.ID != j.ID || j3.Attempts != 2 {
		t.Fatalf("retry: %+v", j3)
	}
	// a crash leaves it running; start-up returns it to the queue
	if n, _ := s.RequeueStale(clock.Add(time.Second)); n != 1 {
		t.Fatalf("requeued %d", n)
	}
	// once finished, the same dedupe value may be queued again
	must(t, s.Enqueue("render", map[string]int{"episode": 1}, JobOptions{Dedupe: "render:1"}))
	s.db.QueryRow(`SELECT count(*) FROM jobs`).Scan(&n)
	if n != 4 {
		t.Fatalf("%d jobs after re-enqueue", n)
	}
}

func TestWrongKeyFailsClearly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phon.db")
	s, err := Open(path, make([]byte, 32))
	must(t, err)
	id, _, _ := s.EnsureShow("https://example.com/feed?token=x")
	s.Close()
	key := make([]byte, 32)
	key[0] = 1
	s2, err := Open(path, key)
	must(t, err)
	defer s2.Close()
	if _, err := s2.ShowForFetch(id); err == nil {
		t.Fatal("decrypted with the wrong key")
	}
}

func TestLooksPrivate(t *testing.T) {
	for u, want := range map[string]bool{
		"https://feed.podbean.com/someshow/feed.xml":             false,
		"https://anchor.fm/s/1abcd234/podcast/rss":               false,
		"https://rss.buzzsprout.com/1234567.rss":                 false,
		"https://media.rss.com/my-show-is-so-good/feed.xml":      false,
		"https://api.riverside.fm/hosting/abCdeFGH.rss":          false,
		"https://www.relay.fm/connected/feed":                    false,
		"https://feeds.simplecast.com/54nAGcIl":                  false,
		"https://example.fm/rss/a1b2cdefghij":                    true,
		"https://show.passport.online/feed/podcast/whatever":     true,
		"https://example.com/feed/podcast/ABCdEfGHijklmNoPQRSTu": true,
		"https://example.com/feed?token=abc":                     true,
		"https://user:pw@example.com/feed":                       true,
	} {
		if got := looksPrivate(u); got != want {
			t.Errorf("looksPrivate(%s) = %v, want %v", u, got, want)
		}
	}
}

func TestAudioOverrideNullClears(t *testing.T) {
	var p SubscriptionPatch
	if err := json.Unmarshal([]byte(`{"audio": null}`), &p); err != nil || !p.Audio.Set || string(p.Audio.Raw) != "null" {
		t.Fatalf("null: %+v %v", p, err)
	}
	var q SubscriptionPatch
	if err := json.Unmarshal([]byte(`{"notify": true}`), &q); err != nil || q.Audio.Set {
		t.Fatalf("absent: %+v %v", q, err)
	}
}

func TestChapterLocationAndSkipDefaults(t *testing.T) {
	s, alice, ep := chapterFixture(t)
	must(t, s.ReplaceChapters(ep, "feed", []NewChapter{
		{Title: "Paris", Start: 0, End: 60, Location: &ChapterLocation{Name: "Paris", Geo: "geo:48.8,2.29", Lat: 48.8, Lon: 2.29}},
		{Title: "Ad", Kind: "ad", Start: 60, End: 90},
		{Title: "Sponsor", Kind: "sponsor", Start: 90, End: 120},
	}))
	cs, err := s.Chapters(alice, ep)
	must(t, err)
	if cs[0].Location == nil || cs[0].Location.Name != "Paris" || cs[0].Location.Lat != 48.8 || cs[1].Location != nil {
		t.Fatalf("locations: %+v %+v", cs[0].Location, cs[1].Location)
	}
	if !cs[1].Skip || !cs[2].Skip || cs[1].SkipWhy != "default" {
		t.Fatalf("defaults: %+v %+v", cs[1], cs[2])
	}
	if got, _ := s.SourceChapters(ep, "feed"); got[0].Location == nil || got[0].Location.OSM != "" {
		t.Fatalf("source chapters lost the location: %+v", got[0])
	}
	settings := json.RawMessage(`{"skip_inserted_ads": false, "skip_sponsor_reads": true}`)
	must(t, s.UpdateUser(alice, UserPatch{Settings: &settings}))
	cs, _ = s.Chapters(alice, ep)
	if cs[1].Skip || !cs[2].Skip {
		t.Fatalf("user settings not applied: ad %v sponsor %v", cs[1].Skip, cs[2].Skip)
	}
}

// Chapters stored without an end (generated ones, a last embedded chapter)
// are listed ending where the next one of their source begins, the last at
// the episode's end; ads and sponsor reads keep their own.
func TestChapterEndsClosed(t *testing.T) {
	s, alice, ep := chapterFixture(t)
	_, err := s.db.Exec(`UPDATE episodes SET duration = 600 WHERE id = ?`, ep)
	must(t, err)
	must(t, s.ReplaceChapters(ep, "generated", []NewChapter{
		{Title: "One", Start: 0}, {Title: "Two", Start: 200}, {Title: "Three", Start: 400},
	}))
	must(t, s.ReplaceChapters(ep, ChapterSourceSponsor, []NewChapter{{Title: "Sponsor", Kind: "sponsor", Start: 250, End: 300}}))
	cs, err := s.Chapters(alice, ep)
	must(t, err)
	want := map[string][2]float64{"One": {0, 200}, "Two": {200, 400}, "Sponsor": {250, 300}, "Three": {400, 600}}
	if len(cs) != len(want) {
		t.Fatalf("chapters: %+v", cs)
	}
	for _, c := range cs {
		if w := want[c.Title]; c.Start != w[0] || c.End != w[1] {
			t.Errorf("%s: %v-%v, want %v-%v", c.Title, c.Start, c.End, w[0], w[1])
		}
	}
	// An unknown length leaves the last open; a stored copy's length wins over the feed's.
	_, err = s.db.Exec(`UPDATE episodes SET duration = 0 WHERE id = ?`, ep)
	must(t, err)
	if cs, _ = s.Chapters(alice, ep); cs[len(cs)-1].End != 0 {
		t.Fatalf("last end without a length: %v", cs[len(cs)-1].End)
	}
	_, err = s.db.Exec(`INSERT INTO assets (episode_id, path, bytes, sha256, content_type, duration, fetched_at, last_used_at) VALUES (?, 'a.mp3', 1, 'x', 'audio/mpeg', 612.5, 1, 1)`, ep)
	must(t, err)
	if cs, _ = s.Chapters(alice, ep); cs[len(cs)-1].End != 612.5 {
		t.Fatalf("last end with a stored copy: %v", cs[len(cs)-1].End)
	}
	// Publisher chapters with their own ends are unchanged.
	must(t, s.ReplaceChapters(ep, "id3", []NewChapter{{Title: "A", Start: 0, End: 90}, {Title: "B", Start: 100}}))
	cs, _ = s.Chapters(alice, ep)
	if cs[0].End != 90 || cs[1].Title != "B" || cs[1].End != 612.5 {
		t.Fatalf("id3: %+v", cs)
	}
}

func chapterFixture(t *testing.T) (*Store, int64, int64) {
	s := testStore(t)
	u, _ := s.CreateUser("u", true)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	must(t, s.Subscribe(u, show, false))
	now := time.Now()
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "Show", Episodes: []EpisodeUpdate{ep(1, now)}, Next: now})
	must(t, err)
	return s, u, res.NewEpisodes[0]
}

func TestRequeueStaleLastAttempt(t *testing.T) {
	s := testStore(t)
	must(t, s.Enqueue("render", map[string]int{"episode": 1}, JobOptions{MaxAttempts: 1}))
	j, _ := s.Claim([]string{"render"})
	if j == nil {
		t.Fatal("no job")
	}
	// the server died during its only attempt
	s.RequeueStale(time.Now().Add(time.Hour))
	var status string
	s.db.QueryRow(`SELECT status FROM jobs WHERE id = ?`, j.ID).Scan(&status)
	if status != "failed" {
		t.Fatalf("status %q, want failed", status)
	}
}

func TestFutureEpisodeDoesNotBlockDelivery(t *testing.T) {
	s := testStore(t)
	clock := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	u, _ := s.CreateUser("u", true)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	must(t, s.Subscribe(u, show, false))
	day := 24 * time.Hour
	eps := []EpisodeUpdate{ep(1, clock.Add(-day)), ep(2, clock.Add(179*365*day))} // misdated year
	_, err := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: eps, Next: clock})
	must(t, err)
	clock = clock.Add(day)
	eps = append(eps, ep(3, clock))
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: eps, Next: clock})
	must(t, err)
	if len(res.Delivered) != 1 {
		t.Fatalf("new episode after a misdated one not delivered: %+v", res.Delivered)
	}
	// rows saved before the fix, with the floor already in the future
	s.db.Exec(`UPDATE shows SET last_episode_at = ? WHERE id = ?`, clock.Add(1000*day).UnixMilli(), show)
	clock = clock.Add(day)
	eps = append(eps, ep(4, clock))
	res, _ = s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: eps, Next: clock})
	if len(res.Delivered) != 1 {
		t.Fatalf("existing future floor still blocks: %+v", res.Delivered)
	}
}

func TestRecentlyFinished(t *testing.T) {
	s := testStore(t)
	now := time.Now()
	day := 24 * time.Hour
	if s.RecentlyFinished("x:1", now.Add(-day), now.Add(-time.Hour)) {
		t.Fatal("no job yet")
	}
	must(t, s.Enqueue("x", 1, JobOptions{Dedupe: "x:1", MaxAttempts: 1}))
	j, _ := s.Claim([]string{"x"})
	if s.RecentlyFinished("x:1", now.Add(-day), now.Add(-time.Hour)) {
		t.Fatal("running is not finished")
	}
	must(t, s.Fail(j.ID, "boom", now))
	if !s.RecentlyFinished("x:1", now.Add(-day), now.Add(-time.Hour)) {
		t.Fatal("a fresh failure must hold off re-queueing")
	}
	if s.RecentlyFinished("x:1", now.Add(time.Minute), now.Add(time.Minute)) {
		t.Fatal("an old failure must not")
	}
}

func TestPrivateChaptersStayPrivate(t *testing.T) {
	s := testStore(t)
	now := time.Now()
	a, _ := s.CreateUser("a", true)
	b, _ := s.CreateUser("b", false)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	must(t, s.Subscribe(a, show, false))
	must(t, s.Subscribe(b, show, false))
	res, _ := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{ep(1, now)}, Next: now})
	e := res.NewEpisodes[0]
	must(t, s.replaceChaptersOwner(a, e, "generated", []NewChapter{{Title: "A's secret", Start: 0, End: 60, ImageURL: "https://example.com/a.jpg"}}))
	var id int64
	s.db.QueryRow(`SELECT id FROM chapters WHERE owner_id = ?`, a).Scan(&id)
	if err := s.SetChapterSkip(b, id, true); err != ErrNotFound {
		t.Fatalf("b ticked a's chapter: %v", err)
	}
	if _, err := s.ChapterImage(b, id); err != ErrNotFound {
		t.Fatalf("b got a's chapter image: %v", err)
	}
	if _, err := s.ChapterImage(a, id); err != nil {
		t.Fatalf("a's own image: %v", err)
	}
	must(t, s.SetChapterSkip(a, id, true))
}

func TestUpdateUserName(t *testing.T) {
	s := testStore(t)
	u, _ := s.CreateUser("u", true)
	str := func(v string) *string { return &v }
	jp := "山田太郎山田太郎山田太郎山田太郎山田太郎山田太郎山田太郎山田太郎山田太郎山田太郎" // 40 runes, 120 bytes
	if err := s.UpdateUser(u, UserPatch{Name: str("  " + jp + " ")}); err != nil {
		t.Fatalf("a valid 40-character name: %v", err)
	}
	for _, bad := range []string{"   ", "a\nb", strings.Repeat("x", 65)} {
		if err := s.UpdateUser(u, UserPatch{Name: str(bad)}); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	big := json.RawMessage(`{"x":"` + strings.Repeat("a", 70000) + `"}`)
	if err := s.UpdateUser(u, UserPatch{Settings: &big}); err == nil {
		t.Fatal("accepted 70 KB of settings")
	}
}

func TestDueShowsSkipsUndecryptable(t *testing.T) {
	s := testStore(t)
	u, _ := s.CreateUser("u", true)
	a, _, _ := s.EnsureShow("https://a.example/feed")
	b, _, _ := s.EnsureShow("https://b.example/feed")
	must(t, s.Subscribe(u, a, false))
	must(t, s.Subscribe(u, b, false))
	s.db.Exec(`UPDATE shows SET feed_url_enc = x'00010203' WHERE id = ?`, a)
	due, err := s.DueShows(10)
	if err != nil || len(due) != 1 || due[0].ID != b {
		t.Fatalf("due %+v, %v", due, err)
	}
	if due, _ := s.DueShows(10); len(due) != 1 {
		t.Fatalf("broken show came back at once: %+v", due)
	}
}

func TestSettingsMerge(t *testing.T) {
	s := testStore(t)
	clock := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	u, _ := s.CreateUser("u", true)
	ms := func(d time.Duration) int64 { return clock.Add(d).UnixMilli() }
	patch := func(at int64, j string) {
		t.Helper()
		raw := json.RawMessage(j)
		must(t, s.UpdateUser(u, UserPatch{SettingsPatch: &raw, SettingsAt: at}))
	}
	get := func() string {
		var v string
		s.db.QueryRow(`SELECT settings FROM users WHERE id = ?`, u).Scan(&v)
		return v
	}
	patch(ms(-10*time.Minute), `{"speed":1.5,"audio":{"bleep":"mute","trim":true},"skip_back":10}`)
	// Phone (earlier change, sent late) and desktop (later change) on different keys: both kept.
	patch(ms(-1*time.Minute), `{"audio":{"bleep":"bleep"}}`)
	patch(ms(-5*time.Minute), `{"speed":2,"audio":{"trim":false}}`)
	// An older change to a key changed since loses.
	patch(ms(-8*time.Minute), `{"audio":{"bleep":"off"},"skip_back":null}`)
	want := `{"audio":{"bleep":"bleep","trim":false},"speed":2}`
	if got := get(); got != want {
		t.Fatalf("merged\n got %s\nwant %s", got, want)
	}
	// Replacing a whole object does not undo a newer change inside it.
	patch(ms(-2*time.Minute), `{"audio":null}`)
	if got := get(); got != want {
		t.Fatalf("older delete of a parent: %s", got)
	}
	// A clock far ahead counts as now.
	patch(ms(48*time.Hour), `{"speed":3}`)
	clock = clock.Add(time.Minute)
	patch(ms(0), `{"speed":1}`)
	if got := get(); !strings.Contains(got, `"speed":1}`) {
		t.Fatalf("future stamp kept: %s", got)
	}
}

func TestClientDeviceCapAndVozDevices(t *testing.T) {
	s := testStore(t)
	clock := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	u, _ := s.CreateUser("u", true)
	must(t, s.SeenDevice(u, "real-browser", ""))
	clock = clock.Add(24 * time.Hour)
	must(t, s.SeenDevice(u, "real-browser", "")) // a second day: established
	for i := range 50 {
		must(t, s.SeenDevice(u, fmt.Sprint("made-up-", i), ""))
	}
	var n int
	s.db.QueryRow(`SELECT count(*) FROM client_devices WHERE user_id = ?`, u).Scan(&n)
	if n != maxClientDevices {
		t.Fatalf("%d devices on record, cap %d", n, maxClientDevices)
	}
	// A made-up id never reaches Voz: the note falls back to the primary device.
	show, _, _ := s.EnsureShow("https://example.com/feed")
	must(t, s.Subscribe(u, show, false))
	res, _ := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{ep(1, clock)}, Next: clock})
	e := res.NewEpisodes[0]
	s.NoteAIDevice(e, u, "made-up-3", DevicePlayed)
	if d, why := s.AIDeviceFor(e); d != "real-browser" || why != DevicePrimary {
		t.Fatalf("voz device %q (%s)", d, why)
	}
	s.NoteAIDevice(e, u, "real-browser", DevicePlayed)
	if d, why := s.AIDeviceFor(e); d != "real-browser" || why != DevicePlayed {
		t.Fatalf("established device %q (%s)", d, why)
	}
	// An idle device makes room for a new one after 30 days.
	clock = clock.Add(31 * 24 * time.Hour)
	must(t, s.SeenDevice(u, "new-phone", ""))
	s.db.QueryRow(`SELECT count(*) FROM client_devices WHERE user_id = ? AND device = 'new-phone'`, u).Scan(&n)
	if n != 1 {
		t.Fatal("no room made for a new device")
	}
}

func TestPruneGrowth(t *testing.T) {
	s := testStore(t)
	now := time.Now()
	s.Now = func() time.Time { return now }
	u, _ := s.CreateUser("u", true)
	old := now.Add(-500 * 24 * time.Hour).UnixMilli()
	s.db.Exec(`INSERT INTO voz_calls (at, episode_id, kind, engine, device, why) VALUES (?, 1, 'transcribe', 'voz', 'd', 'played'), (?, 1, 'transcribe', 'voz', 'd', 'played')`, old, now.UnixMilli())
	s.db.Exec(`INSERT INTO client_device_days (user_id, device, day) VALUES (?, 'd', '2020-01-01'), (?, 'd', ?)`, u, u, now.UTC().Format("2006-01-02"))
	s.db.Exec(`INSERT INTO push_subscriptions (user_id, endpoint_key, endpoint_enc, p256dh, auth, created_at, fail_count) VALUES (?, 'k1', x'00', 'p', 'a', ?, 12), (?, 'k2', x'00', 'p', 'a', ?, 12)`, u, old, u, now.UnixMilli())
	must(t, s.PruneGrowth())
	for table, want := range map[string]int{"voz_calls": 1, "client_device_days": 1, "push_subscriptions": 1} {
		var n int
		s.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n)
		if n != want {
			t.Errorf("%s: %d rows, want %d", table, n, want)
		}
	}
}

func TestStaleRenditionsSpareTheQueue(t *testing.T) {
	s := testStore(t)
	now := time.Now()
	u, _ := s.CreateUser("u", true)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	must(t, s.Subscribe(u, show, false))
	res, _ := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{ep(1, now), ep(2, now)}, Next: now})
	a, b := res.NewEpisodes[0], res.NewEpisodes[1]
	old := now.Add(-90 * 24 * time.Hour).UnixMilli()
	for _, e := range []int64{a, b} {
		s.db.Exec(`INSERT INTO renditions (episode_id, stage, key, settings, status, path, created_at, last_used_at) VALUES (?, 'final', 'k', '{}', 'ready', '/x', ?, ?)`, e, old, old)
	}
	must(t, s.SetState(u, b, StateQueued, 0))
	got, err := s.StaleRenditions(now.Add(-60*24*time.Hour), 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("stale %+v %v (want only the unqueued one)", got, err)
	}
}

func TestTruncKeepsWholeCharacters(t *testing.T) {
	if got := trunc("iPhone de José", 13); got != "iPhone de Jos" {
		t.Fatalf("%q", got)
	}
	if got := trunc("ééé", 3); got != "é" {
		t.Fatalf("half a character kept: %q", got)
	}
}

func TestJobFollowUpWhileRunning(t *testing.T) {
	s := testStore(t)
	o := JobOptions{Dedupe: "ai.chapters:7"}
	must(t, s.Enqueue("ai.chapters", map[string]int{"v": 1}, o))
	j, _ := s.Claim([]string{"ai.chapters"})
	if j == nil {
		t.Fatal("nothing claimed")
	}
	// Asked for twice while it runs: one follow-up, with the newest payload.
	must(t, s.Enqueue("ai.chapters", map[string]int{"v": 2}, o))
	must(t, s.Enqueue("ai.chapters", map[string]int{"v": 3}, JobOptions{Dedupe: o.Dedupe, Priority: 5}))
	var n int
	s.db.QueryRow(`SELECT count(*) FROM jobs WHERE status = 'queued'`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d follow-ups", n)
	}
	// It does not run alongside the first.
	if j2, _ := s.Claim([]string{"ai.chapters"}); j2 != nil {
		t.Fatal("follow-up ran while the first was running")
	}
	// A failed attempt gives way to the follow-up instead of retrying.
	must(t, s.Fail(j.ID, "boom", time.Now()))
	j2, _ := s.Claim([]string{"ai.chapters"})
	if j2 == nil || string(j2.Payload) != `{"v":2}` {
		t.Fatalf("follow-up: %+v", j2)
	}
	s.db.QueryRow(`SELECT count(*) FROM jobs WHERE status IN ('queued', 'running')`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d open jobs after the follow-up started", n)
	}
	// RaiseOnly never adds a follow-up.
	must(t, s.Enqueue("ai.chapters", nil, JobOptions{Dedupe: o.Dedupe, RaiseOnly: true, Priority: 9}))
	s.db.QueryRow(`SELECT count(*) FROM jobs WHERE status = 'queued'`).Scan(&n)
	if n != 0 {
		t.Fatal("RaiseOnly added a job")
	}
}

func TestTranscriptWritesDetectChanges(t *testing.T) {
	s := testStore(t)
	now := time.Now()
	show, _, _ := s.EnsureShow("https://example.com/feed")
	res, _ := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{ep(1, now)}, Next: now})
	e := res.NewEpisodes[0]
	v1 := []byte(`[{"start":0,"end":1,"text":"Hi Jon."}]`)
	must(t, s.PutTranscript(e, TranscriptSTT, "voz", "en", v1))
	labelled := []byte(`[{"start":0,"end":1,"text":"Hi Jon.","speaker_id":"s1"}]`)
	fixed := []byte(`[{"start":0,"end":1,"text":"Hi John."}]`)
	// Speakers were made from v1 and land first.
	must(t, s.PutSpeakers(e, TranscriptSTT, v1, labelled, nil))
	// The fixes were also made from v1: refused, not written over the labels.
	if err := s.PutFixes(e, v1, fixed, []TranscriptFix{{}}); !isErr(err, ErrChanged) {
		t.Fatalf("fixes over newer segments: %v", err)
	}
	// And labels made from old segments are refused too.
	if err := s.PutSpeakers(e, TranscriptSTT, v1, labelled, nil); !isErr(err, ErrChanged) {
		t.Fatalf("labels over newer segments: %v", err)
	}
	if err := s.PutSpeakers(999999, TranscriptSTT, v1, labelled, nil); !isErr(err, ErrNotFound) {
		t.Fatalf("no transcript: %v", err)
	}
	got, _ := s.Transcript(e, TranscriptSTT)
	if string(got.Segments) != string(labelled) {
		t.Fatalf("segments: %s", got.Segments)
	}
}

func isErr(err, target error) bool { return err == target }

func TestAccentMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	st, err := Open(path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.CreateUser("a", true)
	b, _ := st.CreateUser("b", false)
	st.db.Exec(`UPDATE users SET accent = '#c23a22' WHERE id = ?`, a)
	st.db.Exec(`UPDATE users SET accent = '#2F7D4F' WHERE id = ?`, b)
	st.db.Exec(`DELETE FROM schema_migrations WHERE name LIKE '%0021_accent_orange.sql'`)
	st.Close()
	if st, err = Open(path, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ua, _ := st.User(a)
	ub, _ := st.User(b)
	if ua.Accent != "#E0561E" || ub.Accent != "#2F7D4F" {
		t.Fatalf("accents after 0021: %q %q", ua.Accent, ub.Accent)
	}
}

// An untimed publisher transcript never hides a timed one, and is shown in
// paragraphs, not one block (Cockpit Casual).
func TestTimedTranscriptWins(t *testing.T) {
	s := testStore(t)
	now := time.Now()
	show, _, _ := s.EnsureShow("https://example.com/feed")
	res, _ := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{ep(1, now)}, Next: now})
	e := res.NewEpisodes[0]
	block, _ := json.Marshal([]map[string]any{{"start": 0, "text": "Steve Giordano: " + strings.Repeat("We talk about flying. ", 120)}})
	must(t, s.PutTranscript(e, TranscriptFeed, "text", "en", block))
	tr, err := s.Transcript(e, "")
	must(t, err)
	var segs []map[string]any
	json.Unmarshal(tr.Segments, &segs)
	if tr.Source != TranscriptFeed || tr.Timed || len(segs) < 3 || segs[0]["speaker"] != "Steve Giordano" {
		t.Fatalf("untimed alone: %s %v %d %v", tr.Source, tr.Timed, len(segs), segs[0]["speaker"])
	}
	must(t, s.PutTranscript(e, TranscriptSTT, "voz", "en", []byte(`[{"start":0,"end":2,"text":"We talk about flying."}]`)))
	if tr, _ = s.Transcript(e, ""); tr.Source != TranscriptSTT || !tr.Timed {
		t.Fatalf("timed should win: %s %v", tr.Source, tr.Timed)
	}
}

// podcast:soundbite comes with the episode detail, 5 min at most, inside the episode.
func TestSoundbites(t *testing.T) {
	s := testStore(t)
	now := time.Now()
	show, _, _ := s.EnsureShow("https://example.com/feed")
	u, _ := s.CreateUser("u", false)
	s.Subscribe(u, show, false)
	e := ep(1, now)
	e.Duration = 600
	e.Meta = map[string]any{"duration": 600, "soundbites": []map[string]any{{"start": 30, "duration": 20, "title": "Best"}, {"start": 700, "duration": 10}, {"start": 50, "duration": 900}}}
	res, _ := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{e}, Next: now})
	got, err := s.EpisodeFor(u, res.NewEpisodes[0])
	must(t, err)
	if len(got.Soundbites) != 2 || got.Soundbites[0] != (Soundbite{30, 20, "Best"}) || got.Soundbites[1].Duration != 300 {
		t.Fatalf("%+v", got.Soundbites)
	}
}

func TestRefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phon.db")
	s, err := Open(path, make([]byte, 32))
	must(t, err)
	_, err = s.db.Exec(`INSERT INTO schema_migrations (name, applied_at) VALUES ('migrations/9999_future.sql', 1)`)
	must(t, err)
	s.Close()
	if _, err := Open(path, make([]byte, 32)); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("opened a newer schema: %v", err)
	}
}

func TestBackupTo(t *testing.T) {
	s := testStore(t)
	_, err := s.CreateUser("ana", false)
	must(t, err)
	out := filepath.Join(t.TempDir(), "copy.db")
	must(t, s.BackupTo(out))
	c, err := Open(out, make([]byte, 32))
	must(t, err)
	defer c.Close()
	var n int
	must(t, c.db.QueryRow(`SELECT count(*) FROM users`).Scan(&n))
	if n != 1 {
		t.Fatalf("users in the copy: %d", n)
	}
	if err := s.BackupTo(out); err == nil {
		t.Fatal("overwrote an existing file")
	}
}

// 0024: a stored aac/64k (the old default, copied by clients) is dropped so
// the new default applies; any other format choice stays.
func TestAAC96Migration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	st, err := Open(path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.CreateUser("a", false)
	b, _ := st.CreateUser("b", false)
	show, _, _ := st.EnsureShow("https://example.com/feed")
	st.Subscribe(a, show, false)
	st.db.Exec(`UPDATE users SET settings = '{"audio":{"codec":"aac","bitrate":"64k","trim":true},"speeds":{"1":1.1}}' WHERE id = ?`, a)
	st.db.Exec(`UPDATE users SET settings = '{"audio":{"codec":"opus","bitrate":"64k"}}' WHERE id = ?`, b)
	st.db.Exec(`UPDATE subscriptions SET audio = '{"codec":"aac","bitrate":"64k","mono":true}' WHERE user_id = ?`, a)
	st.db.Exec(`DELETE FROM schema_migrations WHERE name LIKE '%0024_aac_96k.sql'`)
	st.Close()
	if st, err = Open(path, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var sa, sb, sub string
	st.db.QueryRow(`SELECT settings FROM users WHERE id = ?`, a).Scan(&sa)
	st.db.QueryRow(`SELECT settings FROM users WHERE id = ?`, b).Scan(&sb)
	st.db.QueryRow(`SELECT audio FROM subscriptions WHERE user_id = ?`, a).Scan(&sub)
	if sa != `{"audio":{"trim":true},"speeds":{"1":1.1}}` || sb != `{"audio":{"codec":"opus","bitrate":"64k"}}` || sub != `{"mono":true}` {
		t.Fatalf("after 0024: %s | %s | %s", sa, sb, sub)
	}
}

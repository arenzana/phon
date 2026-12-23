// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// A public feed and a members' feed of the same show carry the same episode:
// same GUID, title and enclosure. Each stays its own episode, with its own
// audio, analysis, transcript and chapters (ATP 722, December 2026).
func TestSameEpisodeInTwoFeedsStaysApart(t *testing.T) {
	s := testStore(t)
	u, _ := s.CreateUser("u", true)
	public, _, err := s.EnsureShow("https://cdn.example.fm/feed")
	must(t, err)
	member, _, err := s.EnsureShow("https://example.fm/members/feed?token=SECRET")
	must(t, err)
	must(t, s.Subscribe(u, public, false))
	must(t, s.Subscribe(u, member, false))
	now := time.Now()
	same := EpisodeUpdate{GUID: "rfpxexbbqndlzk52", Title: "722: Corporate FOMO", PublishedAt: now,
		EnclosureURL: "https://cdn.example.fm/722.mp3", EnclosureType: "audio/mpeg", Duration: 9501}
	r1, err := s.ApplyFetch(public, ShowUpdate{Title: "Show", Episodes: []EpisodeUpdate{same}, Next: now})
	must(t, err)
	r2, err := s.ApplyFetch(member, ShowUpdate{Title: "Show", Episodes: []EpisodeUpdate{same}, Next: now})
	must(t, err)
	if len(r1.NewEpisodes) != 1 || len(r2.NewEpisodes) != 1 || r1.NewEpisodes[0] == r2.NewEpisodes[0] {
		t.Fatalf("episodes: %v %v", r1.NewEpisodes, r2.NewEpisodes)
	}
	pub, mem := r1.NewEpisodes[0], r2.NewEpisodes[0]

	must(t, s.PutAsset(Asset{EpisodeID: pub, Path: "a/pub.mp3", Bytes: 76, SHA256: "046e", ContentType: "audio/mpeg", Duration: 9501}))
	must(t, s.PutAsset(Asset{EpisodeID: mem, Path: "a/mem.mp3", Bytes: 84, SHA256: "c440", ContentType: "audio/mpeg", Duration: 10590}))
	must(t, s.PutAnalysis(Analysis{EpisodeID: mem, Version: 3, AssetSHA256: "c440", Duration: 10590, Data: json.RawMessage(`{}`)}))
	must(t, s.PutTranscript(mem, TranscriptSTT, "test", "en", []byte(`[{"start":0,"end":5,"text":"members' edition"}]`)))
	must(t, s.ReplaceChapters(mem, ChapterSourceSponsor, []NewChapter{{Kind: "sponsor", Title: "Sponsor: X", Start: 100, End: 200}}))
	must(t, s.ReplaceChapters(mem, "id3", []NewChapter{{Title: "Members only", Start: 0, End: 10590}}))

	if a, _ := s.Asset(pub); a.SHA256 != "046e" {
		t.Errorf("public asset = %+v", a)
	}
	if _, err := s.EpisodeAnalysis(pub); !errors.Is(err, ErrNotFound) {
		t.Errorf("public episode has the members' analysis: %v", err)
	}
	if _, err := s.Transcript(pub, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("public episode has the members' transcript: %v", err)
	}
	cs, err := s.Chapters(u, pub)
	must(t, err)
	if len(cs) != 0 {
		t.Errorf("public episode has the members' chapters: %+v", cs)
	}
	// Leaving the public feed leaves the members' episode alone.
	must(t, s.Unsubscribe(u, public))
	if cs, _ := s.Chapters(u, mem); len(cs) != 2 {
		t.Errorf("members' chapters after leaving the public feed: %+v", cs)
	}
}

type seg struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

func sponsorFixture(t *testing.T, feedURL, link string) (*Store, int64, int64) {
	t.Helper()
	s := testStore(t)
	u, _ := s.CreateUser("u", true)
	show, _, err := s.EnsureShow(feedURL)
	must(t, err)
	must(t, s.Subscribe(u, show, false))
	now := time.Now()
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "Show", Link: link, Episodes: []EpisodeUpdate{ep(1, now)}, Next: now})
	must(t, err)
	return s, u, res.NewEpisodes[0]
}

func putSegs(t *testing.T, s *Store, ep int64, segs []seg) {
	t.Helper()
	b, _ := json.Marshal(segs)
	must(t, s.PutTranscript(ep, TranscriptSTT, "test", "en", b))
}

func byTitle(t *testing.T, s *Store, u, ep int64) map[string]Chapter {
	t.Helper()
	cs, err := s.Chapters(u, ep)
	must(t, err)
	m := map[string]Chapter{}
	for _, c := range cs {
		m[c.Title] = c
	}
	return m
}

// ATP 722 in the members' feed: the detector took two disclaimers and the end
// credits for sponsor reads. None may be skipped; a real read still is.
func TestSponsorCheckMembersFeed(t *testing.T) {
	s, u, ep := sponsorFixture(t, "https://example.fm/members/feed?token=SECRET", "https://example.fm")
	putSegs(t, s, ep, []seg{
		{258.3, 260.3, "By the way, we're sponsored by Claude this episode, disclaimer."},
		{260.6, 267.5, "Thanks for reminding me. Anyway it went really well."},
		{5119.2, 5122.4, "Again, sponsor of this episode, Claude, but whatever."},
		{5122.9, 5132.3, "I have so many uses for running a thing every day and notifying me of problems."},
		{7192.1, 7197.6, "Alright. Thank you to our sponsors this episode, Zoc Doc, Claude, and Aura Frames."},
		{7197.8, 7202.7, "And thanks to our members. You can join us at example dot fm slash join."},
		{8000, 8120, "This episode is brought to you by Zocdoc. Go to zocdoc.com/show to find a doctor."},
	})
	must(t, s.ReplaceChapters(ep, ChapterSourceSponsor, []NewChapter{
		{Kind: "sponsor", Title: "Sponsor: Claude", Start: 258.3, End: 267.5},
		{Kind: "sponsor", Title: "Sponsor: Claude", Start: 5119.2, End: 5132.3},
		{Kind: "sponsor", Title: "Sponsor: Zoc Doc", Start: 7192.1, End: 7202.7},
		{Kind: "sponsor", Title: "Sponsor: Claude", Start: 7192.1, End: 7202.7},
		{Kind: "sponsor", Title: "Sponsor: Aura Frames", Start: 7192.1, End: 7202.7},
		{Kind: "sponsor", Title: "Sponsor: Zocdoc", Start: 8000, End: 8120},
	}))
	cs, err := s.Chapters(u, ep)
	must(t, err)
	if len(cs) != 4 {
		t.Fatalf("want 4 chapters (the three credits merged), got %+v", cs)
	}
	for _, c := range cs[:3] {
		if c.Skip || c.Held == "" {
			t.Errorf("%s at %.1f skipped (held %q)", c.Title, c.Start, c.Held)
		}
	}
	if cs[2].Title != "Sponsors: Zoc Doc, Claude, Aura Frames" {
		t.Errorf("merged title = %q", cs[2].Title)
	}
	if !cs[3].Skip || cs[3].Held != "" {
		t.Errorf("real read with the sponsor's address not skipped: %+v", cs[3])
	}
	// The user's own tick still wins.
	must(t, s.SetChapterSkip(u, cs[1].ID, true))
	if c := byTitle(t, s, u, ep)["Sponsor: Claude"]; c.Start == 5119.2 && !c.Skip {
		t.Errorf("a tick on a held chapter is ignored")
	}
}

func TestSponsorCheckPublicFeed(t *testing.T) {
	s, u, ep := sponsorFixture(t, "https://example.com/feed", "https://example.com")
	putSegs(t, s, ep, []seg{
		{100, 160, "Now a word about our friends at a mattress company, the best sleep of your life."},
		{300, 313, "Again, Claude sponsors this episode, anyway, back to agents."},
		{500, 510, "Thanks to Squarespace, learn more at squarespace.com/show."},
	})
	must(t, s.ReplaceChapters(ep, ChapterSourceSponsor, []NewChapter{
		{Kind: "sponsor", Title: "Sponsor: Long", Start: 100, End: 160},
		{Kind: "sponsor", Title: "Sponsor: Disclaimer", Start: 300, End: 313},
		{Kind: "sponsor", Title: "Sponsor: Tag", Start: 500, End: 510},
	}))
	m := byTitle(t, s, u, ep)
	if !m["Sponsor: Long"].Skip {
		t.Error("a 60 s read in a public feed is not skipped")
	}
	if c := m["Sponsor: Disclaimer"]; c.Skip || c.Held != HeldShort {
		t.Errorf("13 s with no promo cue: %+v", c)
	}
	if !m["Sponsor: Tag"].Skip {
		t.Error("a 10 s tag with the sponsor's address is not skipped")
	}
}

func TestSponsorCheckPublisherChapters(t *testing.T) {
	s, u, ep := sponsorFixture(t, "https://example.com/feed", "https://example.com")
	must(t, s.ReplaceChapters(ep, "id3", []NewChapter{
		{Title: "Topic", Start: 0, End: 1000},
		{Kind: "sponsor", Title: "Sponsor: Zero", Start: 1000, End: 1000},
		{Kind: "sponsor", Title: "Sponsor: Blip", Start: 1000, End: 1003},
		{Title: "More", Start: 1003, End: 2000},
		{Kind: "sponsor", Title: "Sponsor: Cut", Start: 2000, End: 2060},
		{Kind: "sponsor", Title: "Sponsor: Read", Start: 2060, End: 2120},
		{Title: "End", Start: 2120, End: 3000},
	}))
	// No transcript yet: only the markers are held.
	m := byTitle(t, s, u, ep)
	for _, k := range []string{"Sponsor: Zero", "Sponsor: Blip"} {
		if c := m[k]; c.Skip || c.Held != HeldMarker {
			t.Errorf("%s: %+v", k, c)
		}
	}
	if !m["Sponsor: Cut"].Skip || !m["Sponsor: Read"].Skip {
		t.Error("publisher sponsor chapters with no transcript are not skipped")
	}
	// With a transcript, one is skipped only where a sponsor is read.
	putSegs(t, s, ep, []seg{
		{2000, 2060, "So anyway, back to the topic we were discussing before."},
		{2060, 2120, "This episode is brought to you by a sponsor with a great offer."},
	})
	m = byTitle(t, s, u, ep)
	if c := m["Sponsor: Cut"]; c.Skip || c.Held != HeldNoCue {
		t.Errorf("ad cut out, marker kept: %+v", c)
	}
	if !m["Sponsor: Read"].Skip {
		t.Error("a read the transcript confirms is not skipped")
	}
}

func TestPromoCue(t *testing.T) {
	own := showDomains("https://www.atp.fm/", "cdn.atp.fm")
	for text, want := range map[string]bool{
		"go to zocdoc.com/atp":                           true,
		"head to Squarespace dot com slash atp":          true,
		"use promo code ATP for 20% off":                 true,
		"join us at ATP.fm slash join":                   false,
		"join at atp dot fm":                             false,
		"we're sponsored by Claude, disclaimer":          false,
		"I use Claude every day to monitor things":       false,
		"this episode is brought to you by Square Space": true,
	} {
		if got := promoCue(text, own); got != want {
			t.Errorf("promoCue(%q) = %v", text, got)
		}
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"strconv"
	"testing"
	"time"

	"phon/internal/search"
	"phon/internal/store"
)

func TestDiscovery(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.st.CreateUser("alice", false)
	// A followed show whose podroll names a second followed show and two unknown ones.
	friend, _, _ := e.st.EnsureShow("https://friend.example/feed.xml")
	e.st.ApplyFetch(friend, store.ShowUpdate{Title: "Friend Show", ImageURL: "https://friend.example/a.jpg", PodcastGUID: "guid-friend", Next: time.Now()})
	e.st.Subscribe(alice, friend, false)
	host, _, _ := e.st.EnsureShow("https://host.example/feed.xml")
	e.st.ApplyFetch(host, store.ShowUpdate{Title: "Host Show", Next: time.Now(), Meta: map[string]any{"podroll": []map[string]string{
		{"feed_guid": "guid-friend"},
		{"feed_url": "https://stranger.example/feed.xml"},
		{"feed_guid": "guid-unknown", "title": "Named in the feed"},
		{"feed_guid": "guid-nothing"},
		{"title": "friend show"}, // title only, naming a followed show
	}}})
	e.st.Subscribe(alice, host, false)

	e.api.LookupFeed = func(_ context.Context, guid, url string) (*search.Result, error) {
		if url == "https://stranger.example/feed.xml" {
			return &search.Result{Title: "Stranger", ImageURL: "https://stranger.example/s.jpg", FeedURL: "https://cdn.stranger.example/canonical.xml", Source: "podcastindex"}, nil
		}
		return nil, nil
	}
	var pr struct {
		Podroll []DirectoryShow `json:"podroll"`
	}
	if c := e.do(alice, "GET", "/api/shows/"+strconv.FormatInt(host, 10)+"/podroll", nil, &pr); c != 200 {
		t.Fatalf("podroll: %d", c)
	}
	if len(pr.Podroll) != 4 || pr.Podroll[3].ShowID != friend || pr.Podroll[0].ShowID != friend || pr.Podroll[0].Title != "Friend Show" ||
		pr.Podroll[1].Title != "Stranger" || pr.Podroll[1].ImageURL == "" || pr.Podroll[1].ShowID != 0 || pr.Podroll[2].Title != "Named in the feed" {
		t.Fatalf("podroll: %+v", pr.Podroll)
	}

	var rec struct {
		Shows []DirectoryShow `json:"shows"`
	}
	e.do(alice, "GET", "/api/recommended", nil, &rec)
	if len(rec.Shows) != 2 || rec.Shows[0].Title != "Stranger" || len(rec.Shows[0].RecommendedBy) != 1 || rec.Shows[0].RecommendedBy[0].Title != "Host Show" ||
		len(rec.Shows[1].RecommendedBy) != 1 {
		t.Fatalf("recommended (followed shows left out): %+v", rec.Shows)
	}

	if c := e.do(alice, "GET", "/api/trending", nil, nil); c != 503 {
		t.Fatalf("trending without the directory: %d", c)
	}
	e.api.Trending = func(_ context.Context, lang, cat string, n int) ([]search.Result, error) {
		return []search.Result{{Title: "Friend Show", FeedURL: "https://friend.example/feed.xml"}, {Title: "New", FeedURL: "https://new.example/f"}}, nil
	}
	var tr struct {
		Shows []DirectoryShow `json:"shows"`
	}
	e.do(alice, "GET", "/api/trending?lang=en", nil, &tr)
	if len(tr.Shows) != 2 || tr.Shows[0].ShowID != friend || tr.Shows[1].ShowID != 0 {
		t.Fatalf("trending: %+v", tr.Shows)
	}

	e.api.Info = func() map[string]any { return map[string]any{"podping": true} }
	var info map[string]any
	e.do(alice, "GET", "/api/server", nil, &info)
	if info["podping"] != true {
		t.Fatalf("server: %v", info)
	}

	var lib []store.Show
	e.do(alice, "GET", "/api/library", nil, &lib)
	if len(lib) != 2 {
		t.Fatalf("library: %d", len(lib))
	}
}

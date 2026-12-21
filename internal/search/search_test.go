// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSearchOrder(t *testing.T) {
	indexHits, appleHits := 0, 0
	indexBody := `{"feeds":[{"title":"From Index","url":"https://i.example/feed","author":"A","artwork":"https://i.example/a.jpg","episodeCount":7},{"title":"Dead","url":"https://d.example/feed","dead":1}]}`
	indexStatus := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/search/byterm":
			indexHits++
			sum := sha1.Sum([]byte("keysecret1797681600"))
			if r.Header.Get("X-Auth-Key") != "key" || r.Header.Get("X-Auth-Date") != "1797681600" || r.Header.Get("Authorization") != hex.EncodeToString(sum[:]) {
				t.Errorf("bad Podcast Index auth headers: %v", r.Header)
			}
			if r.URL.Query().Get("q") != "atp & friends" {
				t.Errorf("query %q", r.URL.Query().Get("q"))
			}
			w.WriteHeader(indexStatus)
			w.Write([]byte(indexBody))
		case "/apple":
			appleHits++
			w.Write([]byte(`{"results":[{"collectionName":"From Apple","artistName":"B","feedUrl":"https://a.example/feed","artworkUrl600":"https://a.example/600.jpg","trackCount":3},{"collectionName":"No feed"}]}`))
		}
	}))
	defer srv.Close()
	s := &Searcher{IndexKey: "key", IndexSecret: "secret", IndexURL: srv.URL + "/index", AppleURL: srv.URL + "/apple",
		Now: func() time.Time { return time.Unix(1797681600, 0) }}
	ctx := context.Background()

	res, err := s.Podcasts(ctx, " atp & friends ", 10)
	if err != nil || len(res) != 1 || res[0].Source != "podcastindex" || res[0].Episodes != 7 || appleHits != 0 {
		t.Fatalf("index first: %+v %v (apple hits %d)", res, err, appleHits)
	}
	// no match in Podcast Index: fall back to Apple
	indexBody = `{"feeds":[]}`
	res, err = s.Podcasts(ctx, "atp & friends", 10)
	if err != nil || len(res) != 1 || res[0].Source != "apple" || res[0].FeedURL != "https://a.example/feed" {
		t.Fatalf("fallback on no match: %+v %v", res, err)
	}
	// Podcast Index down: still an answer
	indexStatus = 500
	if res, err = s.Podcasts(ctx, "atp & friends", 10); err != nil || len(res) != 1 || res[0].Source != "apple" {
		t.Fatalf("fallback on error: %+v %v", res, err)
	}
	// no Podcast Index credentials: Apple only
	before := indexHits
	s2 := &Searcher{AppleURL: srv.URL + "/apple"}
	if res, err = s2.Podcasts(ctx, "x", 10); err != nil || len(res) != 1 || indexHits != before {
		t.Fatalf("apple only: %+v %v", res, err)
	}
	if res, _ := s2.Podcasts(ctx, "   ", 10); len(res) != 0 {
		t.Fatal("blank query searched")
	}
}

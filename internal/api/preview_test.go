// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"phon/internal/feed"
)

// A show not followed yet opens as a preview read by the server: newest
// episodes first, cached, and a followed show answers with its id.
func TestShowPreview(t *testing.T) {
	e := newEnv(t)
	u, _ := e.st.CreateUser("u", false)
	calls := 0
	e.api.FetchFeed = func(_ context.Context, u string) (*feed.Feed, error) {
		calls++
		if u == "https://bad.example.com/feed" {
			return nil, errors.New("nope")
		}
		now := time.Now()
		return &feed.Feed{Title: "Pod", Author: "A", Funding: []feed.Funding{{URL: "https://x.example/f"}}, Items: []feed.Item{
			{Title: "old", Published: now.Add(-48 * time.Hour)}, {Title: "new", Published: now},
		}}, nil
	}
	var p struct {
		Title    string `json:"title"`
		ShowID   int64  `json:"show_id"`
		Count    int    `json:"episode_count"`
		Episodes []struct {
			Title string `json:"title"`
		} `json:"episodes"`
	}
	path := "/api/shows/preview?feed_url=" + url.QueryEscape("https://pod.example.com/feed")
	if c := e.do(u, "GET", path, nil, &p); c != 200 || p.Title != "Pod" || p.Count != 2 || p.Episodes[0].Title != "new" {
		t.Fatalf("%d %+v", c, p)
	}
	e.do(u, "GET", path, nil, &p)
	if calls != 1 {
		t.Fatalf("not cached: %d fetches", calls)
	}
	if c := e.do(u, "GET", "/api/shows/preview?feed_url="+url.QueryEscape("https://bad.example.com/feed"), nil, nil); c != 502 {
		t.Fatalf("bad feed: %d", c)
	}
	if c := e.do(u, "GET", "/api/shows/preview?feed_url=nope", nil, nil); c != 400 {
		t.Fatalf("not a URL: %d", c)
	}
	show, _, _ := e.st.EnsureShow("https://pod.example.com/feed")
	e.st.Subscribe(u, show, false)
	p.ShowID = 0
	if c := e.do(u, "GET", path, nil, &p); c != 200 || p.ShowID != show {
		t.Fatalf("followed: %d %+v", c, p)
	}
}

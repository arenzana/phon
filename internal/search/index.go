// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrNoIndex is returned when Podcast Index is not configured.
var ErrNoIndex = errors.New("podcast index is not configured")

type indexFeed struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	Author       string `json:"author"`
	Description  string `json:"description"`
	Artwork      string `json:"artwork"`
	Image        string `json:"image"`
	EpisodeCount int    `json:"episodeCount"`
	PodcastGUID  string `json:"podcastGuid"`
	Dead         int    `json:"dead"`
	Language     string `json:"language"`
}

func (f indexFeed) result() Result {
	img := f.Artwork
	if img == "" {
		img = f.Image
	}
	return Result{Title: f.Title, Author: f.Author, Description: f.Description, ImageURL: img, FeedURL: f.URL,
		Episodes: f.EpisodeCount, PodcastGUID: f.PodcastGUID, Source: "podcastindex"}
}

func (s *Searcher) indexGet(ctx context.Context, path string, out any) error {
	if s.IndexKey == "" || s.IndexSecret == "" {
		return ErrNoIndex
	}
	date := strconv.FormatInt(s.Now().Unix(), 10)
	sum := sha1.Sum([]byte(s.IndexKey + s.IndexSecret + date))
	return s.get(ctx, s.IndexURL+path, map[string]string{"X-Auth-Key": s.IndexKey, "X-Auth-Date": date, "Authorization": hex.EncodeToString(sum[:])}, out)
}

// cache keeps directory answers for a while: trending for an hour, single
// feeds (podroll) for a day. Failures are not cached.
type cache struct {
	mu sync.Mutex
	m  map[string]cached
}
type cached struct {
	at  time.Time
	val any
}

func (c *cache) get(key string, ttl time.Duration, now time.Time) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[key]
	if !ok || now.Sub(v.at) > ttl {
		return nil, false
	}
	return v.val, true
}

func (c *cache) put(key string, val any, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) > 5000 {
		c.m = map[string]cached{}
	}
	c.m[key] = cached{now, val}
}

var answers cache

// Trending returns Podcast Index's trending shows, optionally for a
// language ("en", "es") and a category name, cached for an hour.
func (s *Searcher) Trending(ctx context.Context, lang, category string, limit int) ([]Result, error) {
	s.defaults()
	if limit <= 0 || limit > 50 {
		limit = 25
	}
	lang, category = strings.ToLower(strings.TrimSpace(lang)), strings.TrimSpace(category)
	key := "trending|" + lang + "|" + strings.ToLower(category) + "|" + strconv.Itoa(limit)
	if v, ok := answers.get(key, time.Hour, s.Now()); ok {
		return v.([]Result), nil
	}
	q := url.Values{"max": {strconv.Itoa(limit)}}
	if lang != "" {
		q.Set("lang", lang)
	}
	if category != "" {
		q.Set("cat", category)
	}
	var body struct {
		Feeds []indexFeed `json:"feeds"`
	}
	if err := s.indexGet(ctx, "/podcasts/trending?"+q.Encode(), &body); err != nil {
		return nil, err
	}
	out := []Result{}
	for _, f := range body.Feeds {
		if f.URL != "" && f.Dead == 0 {
			out = append(out, f.result())
		}
	}
	answers.put(key, out, s.Now())
	return out, nil
}

// Feed looks one show up by its podcast:guid or feed URL (a podroll
// entry), cached for a day. Nil, nil when the directory does not know it.
func (s *Searcher) Feed(ctx context.Context, guid, feedURL string) (*Result, error) {
	s.defaults()
	var path, key string
	switch {
	case guid != "":
		path, key = "/podcasts/byguid?guid="+url.QueryEscape(guid), "guid|"+guid
	case feedURL != "":
		path, key = "/podcasts/byfeedurl?url="+url.QueryEscape(feedURL), "url|"+feedURL
	default:
		return nil, nil
	}
	if v, ok := answers.get(key, 24*time.Hour, s.Now()); ok {
		return v.(*Result), nil
	}
	var body struct {
		Feed indexFeed `json:"feed"`
	}
	err := s.indexGet(ctx, path, &body)
	if err != nil && !strings.Contains(err.Error(), "status 400") && !strings.Contains(err.Error(), "status 404") {
		return nil, err
	}
	var r *Result
	if err == nil && body.Feed.URL != "" && body.Feed.Dead == 0 {
		res := body.Feed.result()
		r = &res
	}
	answers.put(key, r, s.Now())
	return r, nil
}

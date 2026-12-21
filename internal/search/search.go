// SPDX-License-Identifier: AGPL-3.0-or-later

// Package search finds podcasts in public directories: Podcast Index first,
// and Apple's directory (the iTunes Search API) when Podcast Index has no
// match or is not configured.
package search

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"phon/internal/ua"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Result is one podcast found in a directory.
type Result struct {
	Title       string `json:"title"`
	Author      string `json:"author"`
	Description string `json:"description,omitempty"`
	ImageURL    string `json:"image_url"`
	FeedURL     string `json:"feed_url"`
	Episodes    int    `json:"episodes,omitempty"`
	PodcastGUID string `json:"podcast_guid,omitempty"`
	Source      string `json:"source"` // podcastindex | apple
}

// Searcher queries the directories.
type Searcher struct {
	Client *http.Client
	// Podcast Index API credentials; leave empty to use Apple only.
	IndexKey, IndexSecret string
	UserAgent             string
	Now                   func() time.Time

	// Endpoints, replaceable in tests.
	IndexURL, AppleURL string

	once sync.Once
}

// defaults fills the unset fields, once: searches run concurrently on one
// Searcher.
func (s *Searcher) defaults() { s.once.Do(s.fill) }

func (s *Searcher) fill() {
	if s.Client == nil {
		s.Client = &http.Client{Timeout: 15 * time.Second}
	}
	if s.UserAgent == "" {
		s.UserAgent = ua.String()
	}
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.IndexURL == "" {
		s.IndexURL = "https://api.podcastindex.org/api/1.0"
	}
	if s.AppleURL == "" {
		s.AppleURL = "https://itunes.apple.com/search"
	}
}

// Podcasts searches by free text. A Podcast Index failure is not fatal: the
// Apple directory is tried, and its error is returned only if both fail.
func (s *Searcher) Podcasts(ctx context.Context, query string, limit int) ([]Result, error) {
	s.defaults()
	query = strings.TrimSpace(query)
	if query == "" {
		return []Result{}, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 25
	}
	var indexErr error
	if s.IndexKey != "" && s.IndexSecret != "" {
		res, err := s.index(ctx, query, limit)
		if err == nil && len(res) > 0 {
			return res, nil
		}
		indexErr = err
	}
	res, err := s.apple(ctx, query, limit)
	if err != nil {
		if indexErr != nil {
			return nil, fmt.Errorf("podcast index: %v; apple: %w", indexErr, err)
		}
		return nil, fmt.Errorf("apple: %w", err)
	}
	return res, nil
}

func (s *Searcher) get(ctx context.Context, u string, headers map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", s.UserAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := s.Client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out)
}

func (s *Searcher) index(ctx context.Context, query string, limit int) ([]Result, error) {
	// Podcast Index authentication: SHA-1 of key + secret + the Unix time sent in X-Auth-Date.
	date := strconv.FormatInt(s.Now().Unix(), 10)
	sum := sha1.Sum([]byte(s.IndexKey + s.IndexSecret + date))
	var body struct {
		Feeds []struct {
			Title        string `json:"title"`
			URL          string `json:"url"`
			Author       string `json:"author"`
			Description  string `json:"description"`
			Artwork      string `json:"artwork"`
			Image        string `json:"image"`
			EpisodeCount int    `json:"episodeCount"`
			PodcastGUID  string `json:"podcastGuid"`
			Dead         int    `json:"dead"`
		} `json:"feeds"`
	}
	u := s.IndexURL + "/search/byterm?max=" + strconv.Itoa(limit) + "&q=" + url.QueryEscape(query)
	err := s.get(ctx, u, map[string]string{"X-Auth-Key": s.IndexKey, "X-Auth-Date": date, "Authorization": hex.EncodeToString(sum[:])}, &body)
	if err != nil {
		return nil, err
	}
	out := []Result{}
	for _, f := range body.Feeds {
		if f.URL == "" || f.Dead != 0 {
			continue
		}
		img := f.Artwork
		if img == "" {
			img = f.Image
		}
		out = append(out, Result{Title: f.Title, Author: f.Author, Description: f.Description, ImageURL: img, FeedURL: f.URL,
			Episodes: f.EpisodeCount, PodcastGUID: f.PodcastGUID, Source: "podcastindex"})
	}
	return out, nil
}

func (s *Searcher) apple(ctx context.Context, query string, limit int) ([]Result, error) {
	var body struct {
		Results []struct {
			Name     string `json:"collectionName"`
			Artist   string `json:"artistName"`
			FeedURL  string `json:"feedUrl"`
			Art600   string `json:"artworkUrl600"`
			Art100   string `json:"artworkUrl100"`
			Episodes int    `json:"trackCount"`
		} `json:"results"`
	}
	u := s.AppleURL + "?media=podcast&entity=podcast&limit=" + strconv.Itoa(limit) + "&term=" + url.QueryEscape(query)
	if err := s.get(ctx, u, nil, &body); err != nil {
		return nil, err
	}
	out := []Result{}
	for _, r := range body.Results {
		if r.FeedURL == "" { // Apple lists some shows without a public feed
			continue
		}
		img := r.Art600
		if img == "" {
			img = r.Art100
		}
		out = append(out, Result{Title: r.Name, Author: r.Artist, ImageURL: img, FeedURL: r.FeedURL, Episodes: r.Episodes, Source: "apple"})
	}
	return out, nil
}

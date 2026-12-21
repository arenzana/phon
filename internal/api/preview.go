// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"phon/internal/feed"
)

// A show from Search that the user does not follow yet: the feed read on
// the server (never from the browser), kept for a few minutes.
type previewCache struct {
	mu sync.Mutex
	m  map[string]previewEntry
}

type previewEntry struct {
	f  *feed.Feed
	at time.Time
}

const previewTTL = 10 * time.Minute

func (c *previewCache) get(ctx context.Context, url string, fetch func(context.Context, string) (*feed.Feed, error)) (*feed.Feed, error) {
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]previewEntry{}
	}
	if e, ok := c.m[url]; ok && time.Since(e.at) < previewTTL {
		c.mu.Unlock()
		return e.f, nil
	}
	c.mu.Unlock()
	f, err := fetch(ctx, url)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if len(c.m) > 200 {
		clear(c.m)
	}
	c.m[url] = previewEntry{f, time.Now()}
	c.mu.Unlock()
	return f, nil
}

type previewEpisode struct {
	Title       string `json:"title"`
	PublishedAt int64  `json:"published_at"`
	Duration    int    `json:"duration"`
	Kind        string `json:"kind,omitempty"`
}

// showPreview: GET /api/shows/preview?feed_url=… Users only; the feed is
// fetched by the server.
func (s *Server) showPreview(w http.ResponseWriter, r *http.Request, user int64) error {
	feedURL, err := cleanFeedURL(r.URL.Query().Get("feed_url"))
	if err != nil {
		return bad("not a feed address")
	}
	if id := s.Store.FollowedShowID(user, feedURL, ""); id != 0 {
		writeJSON(w, 200, map[string]any{"show_id": id, "feed_url": feedURL})
		return nil
	}
	if s.FetchFeed == nil {
		return apiError{http.StatusNotImplemented, "not available"}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	f, err := s.previews.get(ctx, feedURL, s.FetchFeed)
	if err != nil {
		return apiError{http.StatusBadGateway, "could not read that feed"}
	}
	items := slices.Clone(f.Items)
	slices.SortStableFunc(items, func(a, b feed.Item) int { return b.Published.Compare(a.Published) })
	eps := []previewEpisode{}
	for _, it := range items {
		if len(eps) == 30 {
			break
		}
		eps = append(eps, previewEpisode{it.Title, it.Published.UnixMilli(), it.Duration, it.EpisodeType})
	}
	writeJSON(w, 200, map[string]any{
		"feed_url": feedURL, "title": f.Title, "author": f.Author, "description": f.Description,
		"image_url": f.Image, "funding": f.Funding, "episode_count": len(f.Items), "episodes": eps,
	})
	return nil
}

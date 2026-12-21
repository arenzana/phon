// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"phon/internal/search"
	"phon/internal/store"
)

// Discovery for the native app and the web (native app request 12, 14, 16).

// DirectoryShow is a show from a directory or a podroll, with show_id when
// the user already follows it.
type DirectoryShow struct {
	search.Result
	FeedGUID      string    `json:"feed_guid,omitempty"`
	ShowID        int64     `json:"show_id,omitempty"`
	RecommendedBy []showRef `json:"recommended_by,omitempty"`
}

type showRef struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

func (s *Server) trending(w http.ResponseWriter, r *http.Request, user int64) error {
	if s.Trending == nil {
		return apiError{http.StatusServiceUnavailable, "trending needs Podcast Index, which is not configured"}
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("max"))
	res, err := s.Trending(r.Context(), q.Get("lang"), q.Get("category"), limit)
	if err != nil {
		return apiError{http.StatusBadGateway, "the directory did not answer"}
	}
	out := make([]DirectoryShow, 0, len(res))
	for _, x := range res {
		out = append(out, DirectoryShow{Result: x, ShowID: s.Store.FollowedShowID(user, x.FeedURL, x.PodcastGUID)})
	}
	writeJSON(w, 200, map[string]any{"shows": out})
	return nil
}

type remoteItem struct {
	FeedGUID string `json:"feed_guid"`
	FeedURL  string `json:"feed_url"`
	Title    string `json:"title"`
	Medium   string `json:"medium"`
}

func podrollOf(sh store.Show) []remoteItem {
	var m struct {
		Podroll []remoteItem `json:"podroll"`
	}
	json.Unmarshal(sh.Meta, &m)
	return m.Podroll
}

// resolve turns podroll entries into shows: followed ones from the library,
// the rest from Podcast Index (in parallel, cached for a day). An entry the
// directory does not know keeps the title the feed gave, if any.
func (s *Server) resolve(ctx context.Context, user int64, items []remoteItem) []DirectoryShow {
	if len(items) > 40 {
		items = items[:40]
	}
	keep := []DirectoryShow{}
	for _, d := range s.lookupAll(ctx, user, items) {
		if d.Title != "" || d.ShowID != 0 { // nothing to show for an unknown, untitled entry
			keep = append(keep, d)
		}
	}
	return keep
}

// lookupAll resolves each item; the result lines up with items.
func (s *Server) lookupAll(ctx context.Context, user int64, items []remoteItem) []DirectoryShow {
	followed := map[string]int64{}
	if lib, err := s.Store.Library(user); err == nil {
		for _, sh := range lib {
			followed[strings.ToLower(strings.TrimSpace(sh.Title))] = sh.ID
		}
	}
	out := make([]DirectoryShow, len(items))
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i, it := range items {
		d := DirectoryShow{Result: search.Result{Title: it.Title, FeedURL: it.FeedURL}, FeedGUID: it.FeedGUID}
		id := s.Store.FollowedShowID(user, it.FeedURL, it.FeedGUID)
		if id == 0 && it.FeedURL == "" && it.FeedGUID == "" {
			id = followed[strings.ToLower(strings.TrimSpace(it.Title))] // a title-only entry naming a followed show
		}
		if id != 0 {
			if sh, err := s.Store.SubscribedShow(user, id); err == nil {
				d.ShowID, d.Title, d.Author, d.ImageURL = id, sh.Title, sh.Author, sh.ImageURL
				d.Source = "library"
				if sh.Private {
					d.FeedURL = "" // a private feed URL is a capability
				}
			}
			out[i] = d
			continue
		}
		out[i] = d
		if s.LookupFeed == nil {
			continue
		}
		wg.Add(1)
		go func(i int, it remoteItem) {
			defer wg.Done()
			res, err := s.LookupFeed(ctx, it.FeedGUID, it.FeedURL)
			if err != nil || res == nil {
				return
			}
			out[i].Result = *res
			if out[i].PodcastGUID == "" {
				out[i].PodcastGUID = it.FeedGUID
			}
			out[i].ShowID = s.Store.FollowedShowID(user, res.FeedURL, res.PodcastGUID)
			if out[i].ShowID == 0 {
				out[i].ShowID = followed[strings.ToLower(strings.TrimSpace(res.Title))]
			}
		}(i, it)
	}
	wg.Wait()
	return out
}

func (s *Server) podroll(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	sh, err := s.Store.SubscribedShow(user, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"podroll": s.resolve(r.Context(), user, podrollOf(sh))})
	return nil
}

// recommended gathers the podrolls of every followed show, leaving out
// shows already followed, most recommended first.
func (s *Server) recommended(w http.ResponseWriter, r *http.Request, user int64) error {
	lib, err := s.Store.Library(user)
	if err != nil {
		return err
	}
	type entry struct {
		item remoteItem
		by   []showRef
	}
	seen := map[string]*entry{}
	var order []string
	for _, sh := range lib {
		for _, it := range podrollOf(sh) {
			key := "guid:" + strings.ToLower(it.FeedGUID)
			switch {
			case it.FeedGUID != "":
			case it.FeedURL != "":
				key = "url:" + store.FeedKey(it.FeedURL)
			case strings.TrimSpace(it.Title) != "":
				key = "title:" + strings.ToLower(strings.TrimSpace(it.Title))
			default:
				continue
			}
			if s.Store.FollowedShowID(user, it.FeedURL, it.FeedGUID) != 0 {
				continue
			}
			e := seen[key]
			if e == nil {
				e = &entry{item: it}
				seen[key] = e
				order = append(order, key)
			}
			e.by = append(e.by, showRef{sh.ID, sh.Title})
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return len(seen[order[i]].by) > len(seen[order[j]].by) })
	if len(order) > 30 {
		order = order[:30]
	}
	items := make([]remoteItem, len(order))
	for i, k := range order {
		items[i] = seen[k].item
	}
	out := []DirectoryShow{}
	for i, d := range s.lookupAll(r.Context(), user, items) {
		if d.ShowID != 0 || d.Title == "" { // followed after all (matched by the directory or by title), or nothing to show
			continue
		}
		d.RecommendedBy = seen[order[i]].by
		out = append(out, d)
	}
	writeJSON(w, 200, map[string]any{"shows": out})
	return nil
}

func (s *Server) serverInfo(w http.ResponseWriter, r *http.Request, user int64) error {
	info := map[string]any{}
	if s.Info != nil {
		info = s.Info()
	}
	info["edge_enabled"] = s.Store.EdgeEnabled()
	// What each family's "latest" resolves to, so devices on their own key
	// using family names pick the same model as the server.
	info["ai_models"] = s.Store.FamilyModels()
	writeJSON(w, 200, info)
	return nil
}

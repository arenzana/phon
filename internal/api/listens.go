// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"phon/internal/store"
)

// Listening history and stats (docs/api.md, "Listening history and stats").

func (s *Server) addListens(w http.ResponseWriter, r *http.Request, user int64) error {
	var in []store.ListenSpan
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if len(in) > store.MaxListenBatch {
		return bad("too many spans in one request")
	}
	res, err := s.Store.AddListens(user, in)
	if err != nil {
		return err
	}
	writeJSON(w, 200, res)
	return nil
}

func (s *Server) deleteListens(w http.ResponseWriter, r *http.Request, user int64) error {
	if err := s.Store.DeleteListens(user); err != nil {
		return err
	}
	s.changed(user)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request, user int64) error {
	q := r.URL.Query()
	st, err := s.Store.Stats(user, q.Get("range"), q.Get("date"))
	if errors.Is(err, store.ErrBadStatsQuery) {
		return bad("%s", err.Error())
	}
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, st)
	return nil
}

type exportSubscription struct {
	ShowID       int64              `json:"show_id"`
	Title        string             `json:"title"`
	FeedURL      string             `json:"feed_url"`
	SubscribedAt int64              `json:"subscribed_at"`
	Settings     store.Subscription `json:"settings"`
}

type exportBookmark struct {
	EpisodeID int64   `json:"episode_id"`
	Position  float64 `json:"position"`
	Note      string  `json:"note"`
	At        int64   `json:"at"`
}

// export is a copy of the user's own data as one JSON download. Secrets
// (passkeys, sessions, device keys, codes, push, AI keys) and the debug log
// are left out on purpose.
func (s *Server) export(w http.ResponseWriter, r *http.Request, user int64) error {
	u, err := s.Store.User(user)
	if err != nil {
		return err
	}
	shows, err := s.Store.Library(user)
	if err != nil {
		return err
	}
	subs := []exportSubscription{}
	for _, sh := range shows {
		feedURL, err := s.Store.FeedURLForOwner(user, sh.ID)
		if err != nil {
			return err
		}
		set := sh.Subscription
		set.PlayShare = nil
		subs = append(subs, exportSubscription{ShowID: sh.ID, Title: sh.Title, FeedURL: feedURL, SubscribedAt: sh.SubscribedAt, Settings: set})
	}
	eps, err := s.Store.ExportEpisodes(user)
	if err != nil {
		return err
	}
	bms, err := s.Store.Bookmarks(user, 0)
	if err != nil {
		return err
	}
	marks := []exportBookmark{}
	for _, b := range bms {
		if !b.Deleted {
			marks = append(marks, exportBookmark{EpisodeID: b.EpisodeID, Position: b.Position, Note: b.Note, At: b.At})
		}
	}
	spans, err := s.Store.ListenSpans(user)
	if err != nil {
		return err
	}
	days, err := s.Store.ListenDays(user)
	if err != nil {
		return err
	}
	version := ""
	if s.Info != nil {
		version, _ = s.Info()["version"].(string)
	}
	now := time.Now()
	doc := map[string]any{
		"format": "phon-export", "version": 1, "exported_at": now.UnixMilli(), "server": version,
		"account": map[string]any{"id": u.ID, "name": u.Name, "created_at": u.CreatedAt, "theme": u.Theme, "accent": u.Accent,
			"icon": u.Icon, "settings": json.RawMessage(u.Settings)},
		"subscriptions": subs, "episodes": eps, "bookmarks": marks, "listen_spans": spans, "listen_days": days,
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="phon-export-`+now.Format("2006-01-02")+`.json"`)
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetIndent("", " ")
	return enc.Encode(doc)
}

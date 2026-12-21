// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"errors"
	"net/http"
	"strconv"

	"phon/internal/store"
)

// Bookmarks (native app request 10): "Bookmark this moment" in the player.

func (s *Server) addBookmark(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Position *float64 `json:"position"`
		At       int64    `json:"at"`
		Note     string   `json:"note"`
		ClientID string   `json:"client_id"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Position == nil {
		return bad("position is required")
	}
	b, err := s.Store.AddBookmark(user, id, in.ClientID, *in.Position, in.Note, in.At)
	if errors.Is(err, store.ErrBadBookmark) {
		return invalid(err)
	}
	if err != nil {
		return err
	}
	s.changed(user)
	writeJSON(w, http.StatusCreated, b)
	return nil
}

func (s *Server) listBookmarks(w http.ResponseWriter, r *http.Request, user int64) error {
	ep, _ := strconv.ParseInt(r.URL.Query().Get("episode_id"), 10, 64)
	list, err := s.Store.Bookmarks(user, ep)
	if err != nil {
		return err
	}
	writeJSON(w, 200, list)
	return nil
}

func (s *Server) deleteBookmark(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteBookmark(user, id); err != nil {
		return err
	}
	s.changed(user)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

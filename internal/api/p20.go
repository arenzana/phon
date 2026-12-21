// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"phon/internal/store"
)

// Podcasting 2.0 tags that need the server: pictures of podcast:person and
// podcast:trailer audio, both from Phon's origin (the web's CSP and
// privacy: listeners never fetch from publishers).

func index(r *http.Request, key string) (int, error) {
	n, err := strconv.Atoi(r.PathValue(key))
	if err != nil || n < 0 {
		return 0, store.ErrNotFound
	}
	return n, nil
}

func metaList(meta any, key string) []map[string]any {
	b, err := json.Marshal(meta)
	if err != nil {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	var out []map[string]any
	json.Unmarshal(m[key], &out)
	return out
}

func httpURL(v any) string {
	s, _ := v.(string)
	if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") {
		return s
	}
	return ""
}

// personArt serves the picture of an episode's n-th person: the episode's
// own podcast:person list, else the show's (as the clients pick them).
func (s *Server) personArt(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	n, err := index(r, "n")
	if err != nil {
		return err
	}
	e, err := s.Store.EpisodeFor(user, id)
	if err != nil {
		return err
	}
	persons := named(metaList(e.Meta, "persons"))
	if len(persons) == 0 {
		if sh, err := s.Store.SubscribedShow(user, e.ShowID); err == nil {
			persons = named(metaList(sh.Meta, "persons"))
		}
	}
	if n >= len(persons) {
		return store.ErrNotFound
	}
	return s.art(w, r, httpURL(persons[n]["image"]))
}

func named(ps []map[string]any) []map[string]any {
	var out []map[string]any
	for _, p := range ps {
		if n, _ := p["name"].(string); strings.TrimSpace(n) != "" {
			out = append(out, p)
		}
	}
	return out
}

// trailerAudio plays a show's n-th podcast:trailer.
func (s *Server) trailerAudio(w http.ResponseWriter, r *http.Request, user int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	n, err := index(r, "n")
	if err != nil {
		return err
	}
	sh, err := s.Store.SubscribedShow(user, id)
	if err != nil {
		return err
	}
	ts := metaList(sh.Meta, "trailers")
	if n >= len(ts) || httpURL(ts[n]["url"]) == "" || s.Remote == nil {
		return store.ErrNotFound
	}
	s.Remote(w, r, httpURL(ts[n]["url"]))
	return nil
}

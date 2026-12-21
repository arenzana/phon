// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ChapterSourceSponsor holds sponsor reads found in the transcript by the
// sponsors AI role. Like "detected", these chapters are always shown next to
// the episode's best chapter source.
const ChapterSourceSponsor = "sponsor"

// AIContext is what the AI jobs know of an episode besides its audio and
// transcript: names and words that help speech recognition spell things as
// published. Read without a user check: never hand it to a client.
type AIContext struct {
	ShowID          int64
	ShowTitle       string
	ShowAuthor      string
	ShowDescription string
	Title           string
	Notes           string // the episode description (show notes), HTML kept
	Language        string // the spoken language when known, else the feed's
	FeedLanguage    string
	SpokenLanguage  string   // detected from the audio (Ear), "" when not yet
	People          []string // podcast:person names (episode first, then the show's regulars)
}

// AIContextFor returns an episode's AI context. ErrNotFound when it does not exist.
func (s *Store) AIContextFor(episodeID int64) (AIContext, error) {
	var c AIContext
	err := s.db.QueryRow(`SELECT e.show_id, s.title, s.author, s.description, e.title, e.description, s.language, e.spoken_language
		FROM episodes e JOIN shows s ON s.id = e.show_id WHERE e.id = ?`, episodeID).
		Scan(&c.ShowID, &c.ShowTitle, &c.ShowAuthor, &c.ShowDescription, &c.Title, &c.Notes, &c.FeedLanguage, &c.Language)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.SpokenLanguage = c.Language
	if c.Language == "" {
		c.Language = c.FeedLanguage
	}
	rows, err := s.db.Query(`SELECT name FROM episode_people WHERE episode_id = ?
		UNION ALL
		SELECT name FROM (SELECT name, count(*) n FROM episode_people WHERE show_id = ? GROUP BY name_key ORDER BY n DESC LIMIT 20)`,
		episodeID, c.ShowID)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return c, err
		}
		if !seen[n] {
			seen[n] = true
			c.People = append(c.People, n)
		}
	}
	return c, rows.Err()
}

// KVWithPrefix returns every kv entry whose key starts with prefix.
func (s *Store) KVWithPrefix(prefix string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM kv WHERE substr(key, 1, ?) = ?`, len(prefix), prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// DeleteKV removes a kv entry.
func (s *Store) DeleteKV(key string) error {
	_, err := s.db.Exec(`DELETE FROM kv WHERE key = ?`, key)
	return err
}

// AISpentThisMonth is this month's spend on the server's keys (own keys
// excluded), in millionths of a US dollar.
func (s *Store) AISpentThisMonth() (int64, error) {
	var total int64
	err := s.db.QueryRow(`SELECT coalesce(sum(cost_micros), 0) FROM ai_usage WHERE month = ? AND own_key = 0`, s.month()).Scan(&total)
	return total, err
}

// Month is the current spend month, "YYYY-MM" in UTC.
func (s *Store) Month() string { return s.month() }

// HasChapters reports whether an episode has chapters from any of the sources.
func (s *Store) HasChapters(episodeID int64, sources ...string) (bool, error) {
	for _, src := range sources {
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM chapters WHERE episode_id = ? AND source = ? AND owner_id = 0`, episodeID, src).Scan(&n); err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
	}
	return false, nil
}

// RecentAssets lists episodes whose audio Phon stored since the given time, newest first.
func (s *Store) RecentAssets(since int64, limit int) ([]int64, error) {
	rows, err := s.db.Query(`SELECT episode_id FROM assets WHERE fetched_at >= ? ORDER BY fetched_at DESC LIMIT ?`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// AIKeyFor returns a provider's stored base URL and key (the server's when
// owner is 0); ErrNotFound when none is stored.
func (s *Store) AIKeyFor(owner int64, provider string) (baseURL, key string, err error) {
	var enc []byte
	err = s.db.QueryRow(`SELECT base_url, key_enc FROM ai_keys WHERE owner = ? AND provider = ?`, owner, provider).Scan(&baseURL, &enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil || len(enc) == 0 {
		return baseURL, "", err
	}
	key, err = s.open(enc)
	return baseURL, key, err
}

// NewAudioHours is the audio published in the last days by shows anyone
// subscribes to, in hours: the volume the AI roles could see.
func (s *Store) NewAudioHours(days int) (float64, error) {
	since := s.Now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	var secs float64
	err := s.db.QueryRow(`SELECT coalesce(sum(e.duration), 0) FROM episodes e
		WHERE e.published_at >= ? AND e.gone = 0 AND EXISTS (SELECT 1 FROM subscriptions sub WHERE sub.show_id = e.show_id)`, since).Scan(&secs)
	return secs / 3600, err
}

// AIFailuresThisMonth counts AI jobs that failed for good this month and
// still need attention (openFailure), by job kind.
func (s *Store) AIFailuresThisMonth() (map[string]int, error) {
	now := s.Now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	rows, err := s.db.Query(`SELECT kind, count(*) FROM jobs j WHERE kind LIKE 'ai.%' AND finished_at >= ? AND `+openFailure+`
		GROUP BY kind`, start)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// AIHours is the audio, in hours, that the AI roles would have processed
// in the last days: episodes someone queued, started or played (or that
// were prepared in full) with that activity in the window, plus new
// episodes of shows someone has on "Always" (the setting, or a learned
// share of 80% or more). The basis for the admin page's cost estimates.
func (s *Store) AIHours(days int) (float64, error) {
	since := s.Now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	dur := map[int64]float64{}
	rows, err := s.db.Query(`SELECT DISTINCT e.id, e.duration FROM user_episodes ue JOIN episodes e ON e.id = ue.episode_id
		WHERE (ue.state IN ('queued', 'played') OR ue.position > 0 OR ue.played_at > 0 OR ue.prepared >= ?)
		AND max(ue.state_at, ue.position_at, ue.played_at) >= ?`, LevelAlways, since)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var id int64
		var d float64
		if err := rows.Scan(&id, &d); err != nil {
			rows.Close()
			return 0, err
		}
		dur[id] = d
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	// Shows on "Always" for someone: their new episodes count in full.
	type sub struct {
		user, show int64
		mode       string
	}
	var subs []sub
	rows, err = s.db.Query(`SELECT user_id, show_id, prepare FROM subscriptions WHERE prepare != ?`, PrepareNever)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var x sub
		if err := rows.Scan(&x.user, &x.show, &x.mode); err != nil {
			rows.Close()
			return 0, err
		}
		subs = append(subs, x)
	}
	rows.Close()
	always := map[int64]bool{}
	for _, x := range subs {
		if always[x.show] {
			continue
		}
		if x.mode == PrepareAlways {
			always[x.show] = true
			continue
		}
		if share, n, err := s.PlayShare(x.user, x.show, 0); err == nil && LevelFor(PrepareAuto, share, n) == LevelAlways {
			always[x.show] = true
		}
	}
	for show := range always {
		rows, err := s.db.Query(`SELECT id, duration FROM episodes WHERE show_id = ? AND published_at >= ? AND gone = 0`, show, since)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var id int64
			var d float64
			if err := rows.Scan(&id, &d); err == nil {
				dur[id] = d
			}
		}
		rows.Close()
	}
	var secs float64
	for _, d := range dur {
		secs += d
	}
	return secs / 3600, nil
}

// SetSpokenLanguage stores the language an episode is spoken in (Ear).
func (s *Store) SetSpokenLanguage(episodeID int64, lang string) error {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang == "" || len(lang) > 8 {
		return nil
	}
	res, err := s.db.Exec(`UPDATE episodes SET spoken_language = ? WHERE id = ? AND spoken_language IS NOT ?`, lang, episodeID, lang)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		s.episodeEvent(episodeID, "language")
	}
	return nil
}

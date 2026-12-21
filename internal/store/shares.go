// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"math/big"
)

// A Share is a public share link (/s/{id}). It records what was shared and
// how it looks, never who shared it.
type Share struct {
	ID        string  `json:"id"`
	Kind      string  `json:"kind"` // episode | moment | show | clip | quote
	ShowID    int64   `json:"show_id"`
	EpisodeID int64   `json:"episode_id,omitempty"`
	Start     float64 `json:"start,omitempty"`
	End       float64 `json:"end,omitempty"`
	Quote     string  `json:"quote,omitempty"`
	Speaker   string  `json:"speaker,omitempty"`
	Theme     string  `json:"theme"`
	CreatedAt int64   `json:"created_at"`
	RevokedAt int64   `json:"revoked_at,omitempty"`
}

// ShareKinds are the kinds a share can be.
var ShareKinds = map[string]bool{"episode": true, "moment": true, "show": true, "clip": true, "quote": true}

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func shareID() (string, error) {
	b := make([]byte, 8)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(62))
		if err != nil {
			return "", err
		}
		b[i] = base62[n.Int64()]
	}
	return string(b), nil
}

// CreateShare stores sh under a new random id and returns it.
func (s *Store) CreateShare(sh Share) (Share, error) {
	sh.CreatedAt = s.now()
	var ep any
	if sh.EpisodeID != 0 {
		ep = sh.EpisodeID
	}
	for range 5 { // 62^8: a collision is all but impossible; retry anyway
		id, err := shareID()
		if err != nil {
			return Share{}, err
		}
		_, err = s.db.Exec(`INSERT INTO shares (id, kind, show_id, episode_id, start, end, quote, speaker, theme, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, sh.Kind, sh.ShowID, ep, sh.Start, sh.End, sh.Quote, sh.Speaker, sh.Theme, sh.CreatedAt)
		if err == nil {
			sh.ID = id
			return sh, nil
		}
		if !isUnique(err) {
			return Share{}, err
		}
	}
	return Share{}, errors.New("share: no free id")
}

// GetShare returns a share, revoked or not (RevokedAt says which).
func (s *Store) GetShare(id string) (Share, error) {
	var sh Share
	var ep sql.NullInt64
	err := s.db.QueryRow(`SELECT id, kind, show_id, episode_id, start, end, quote, speaker, theme, created_at, revoked_at FROM shares WHERE id = ?`, id).
		Scan(&sh.ID, &sh.Kind, &sh.ShowID, &ep, &sh.Start, &sh.End, &sh.Quote, &sh.Speaker, &sh.Theme, &sh.CreatedAt, &sh.RevokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return sh, ErrNotFound
	}
	sh.EpisodeID = ep.Int64
	return sh, err
}

// RevokeShare takes a share link down for good (its page answers 410).
func (s *Store) RevokeShare(id string) error {
	res, err := s.db.Exec(`UPDATE shares SET revoked_at = ? WHERE id = ? AND revoked_at = 0`, s.now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.GetShare(id); err != nil {
			return err
		}
	}
	return nil
}

// SharePublic is what a share's public page and images may show: only what
// the feed publishes. Private feeds (a personal token in the URL) are never
// shared: ok is false for them.
type SharePublic struct {
	ShowTitle, ShowAuthor, ShowImage, ShowLanguage, PodcastGUID, FeedURL string
	ShowDescription                                                      string
	EpisodeTitle, EpisodeImage, EpisodeGUID, EpisodeDescription          string
	PublishedAt                                                          int64
	Duration                                                             float64
	Number                                                               int
	Gone                                                                 bool
	AudioURL, AudioType                                                  string
	Episodes                                                             int     // in the feed now
	GapDays                                                              float64 // usual days between episodes, 0 = unknown
}

// ShareSource reads the public data for a show and (episodeID != 0) episode.
// ErrPrivateFeed for a private feed.
func (s *Store) ShareSource(showID, episodeID int64) (SharePublic, error) {
	var p SharePublic
	var private bool
	var feedEnc []byte
	err := s.db.QueryRow(`SELECT title, author, image_url, language, podcast_guid, description, private, feed_url_enc FROM shows WHERE id = ?`, showID).
		Scan(&p.ShowTitle, &p.ShowAuthor, &p.ShowImage, &p.ShowLanguage, &p.PodcastGUID, &p.ShowDescription, &private, &feedEnc)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	if private {
		return p, ErrPrivateFeed
	}
	if p.FeedURL, err = s.open(feedEnc); err != nil {
		return p, err
	}
	s.db.QueryRow(`SELECT count(*) FROM episodes WHERE show_id = ? AND gone = 0`, showID).Scan(&p.Episodes)
	if pace, err := s.ShowPace(showID); err == nil {
		p.GapDays = pace.GapDays
	}
	if episodeID == 0 {
		return p, nil
	}
	var encl []byte
	err = s.db.QueryRow(`SELECT title, CASE WHEN image_url != '' THEN image_url ELSE ? END, guid, description, published_at, duration, number, gone, enclosure_url_enc, enclosure_type
		FROM episodes WHERE id = ? AND show_id = ?`, p.ShowImage, episodeID, showID).
		Scan(&p.EpisodeTitle, &p.EpisodeImage, &p.EpisodeGUID, &p.EpisodeDescription, &p.PublishedAt, &p.Duration, &p.Number, &p.Gone, &encl, &p.AudioType)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	if len(encl) > 0 {
		p.AudioURL, _ = s.open(encl)
	}
	return p, nil
}

// ErrPrivateFeed: the show's feed carries a personal token, so nothing of it is public.
var ErrPrivateFeed = errors.New("this show's feed is private")

// FeedChapters are the chapters the feed itself publishes (public), in order.
func (s *Store) FeedChapters(episodeID int64) ([]Chapter, error) {
	rows, err := s.db.Query(`SELECT id, title, start, end FROM chapters WHERE episode_id = ? AND source = 'feed' ORDER BY start`, episodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chapter
	for rows.Next() {
		var c Chapter
		if err := rows.Scan(&c.ID, &c.Title, &c.Start, &c.End); err != nil {
			return nil, err
		}
		c.Source = "feed"
		out = append(out, c)
	}
	return out, rows.Err()
}

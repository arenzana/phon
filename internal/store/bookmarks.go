// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"errors"
	"strings"
)

// Bookmark is a moment in an episode a listener wanted to keep.
type Bookmark struct {
	ID           int64   `json:"id"`
	EpisodeID    int64   `json:"episode_id"`
	ClientID     string  `json:"client_id,omitempty"`
	Position     float64 `json:"position"` // source seconds
	Note         string  `json:"note"`
	At           int64   `json:"at"` // when it was made (client time, ms)
	CreatedAt    int64   `json:"created_at"`
	Deleted      bool    `json:"deleted,omitempty"` // only in sync: remove it locally
	Seq          int64   `json:"seq"`
	ShowID       int64   `json:"show_id"`
	EpisodeTitle string  `json:"episode_title"`
	ShowTitle    string  `json:"show_title"`
}

// ErrBadBookmark is returned for a bookmark the server cannot store.
var ErrBadBookmark = errors.New("position must be 0 or more and the note at most 500 characters")

// AddBookmark stores a bookmark; the same client_id again returns the first one.
func (s *Store) AddBookmark(userID, episodeID int64, clientID string, position float64, note string, at int64) (Bookmark, error) {
	note = strings.TrimSpace(note)
	clientID = strings.TrimSpace(clientID)
	if position < 0 || len([]rune(note)) > 500 || len(clientID) > 64 {
		return Bookmark{}, ErrBadBookmark
	}
	now := s.now()
	if at <= 0 || at > now+24*3600_000 {
		at = now
	}
	var id int64
	err := s.tx(func(tx *sql.Tx) error {
		if err := canSeeTx(tx, userID, episodeID); err != nil {
			return err
		}
		if clientID != "" {
			if err := tx.QueryRow(`SELECT id FROM bookmarks WHERE user_id = ? AND client_id = ?`, userID, clientID).Scan(&id); err == nil {
				return nil
			}
		}
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		return tx.QueryRow(`INSERT INTO bookmarks (user_id, episode_id, client_id, position, note, at, created_at, seq) VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			userID, episodeID, clientID, position, note, at, now, seq).Scan(&id)
	})
	if err != nil {
		return Bookmark{}, err
	}
	list, err := s.bookmarks(`b.user_id = ? AND b.id = ?`, userID, id)
	if err != nil || len(list) == 0 {
		return Bookmark{}, ErrNotFound
	}
	return list[0], nil
}

// DeleteBookmark removes a bookmark (kept as a tombstone for sync).
func (s *Store) DeleteBookmark(userID, id int64) error {
	return s.tx(func(tx *sql.Tx) error {
		var deleted bool
		if err := tx.QueryRow(`SELECT deleted FROM bookmarks WHERE id = ? AND user_id = ?`, id, userID).Scan(&deleted); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if deleted {
			return nil
		}
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE bookmarks SET deleted = 1, note = '', seq = ? WHERE id = ?`, seq, id)
		return err
	})
}

// Bookmarks lists a user's bookmarks, newest first; episodeID 0 = all.
func (s *Store) Bookmarks(userID, episodeID int64) ([]Bookmark, error) {
	if episodeID != 0 {
		return s.bookmarks(`b.user_id = ? AND b.deleted = 0 AND b.episode_id = ? ORDER BY b.position`, userID, episodeID)
	}
	return s.bookmarks(`b.user_id = ? AND b.deleted = 0 ORDER BY b.at DESC, b.id DESC`, userID)
}

func (s *Store) bookmarks(where string, args ...any) ([]Bookmark, error) {
	rows, err := s.db.Query(`SELECT b.id, b.episode_id, b.client_id, b.position, b.note, b.at, b.created_at, b.deleted, b.seq, e.show_id, e.title, sh.title
		FROM bookmarks b JOIN episodes e ON e.id = b.episode_id JOIN shows sh ON sh.id = e.show_id WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bookmark{}
	for rows.Next() {
		var b Bookmark
		if err := rows.Scan(&b.ID, &b.EpisodeID, &b.ClientID, &b.Position, &b.Note, &b.At, &b.CreatedAt, &b.Deleted, &b.Seq, &b.ShowID, &b.EpisodeTitle, &b.ShowTitle); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"errors"
)

// ChapterImage returns a chapter's image URL if the user follows its show.
func (s *Store) ChapterImage(userID, chapterID int64) (string, error) {
	var u string
	err := s.db.QueryRow(`SELECT c.image_url FROM chapters c
		JOIN episodes e ON e.id = c.episode_id
		JOIN subscriptions sub ON sub.show_id = e.show_id AND sub.user_id = ?
		WHERE c.id = ? AND c.owner_id IN (0, ?)`, userID, chapterID, userID).Scan(&u)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && u == "") {
		return "", ErrNotFound
	}
	return u, err
}

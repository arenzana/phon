// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"
)

// Prepare modes for a subscription ("Prepare new episodes" on the show page).
const (
	PrepareAuto   = "auto"   // learned from what the person plays
	PrepareAlways = "always" // as if they always play it
	PrepareNever  = "never"
)

// Prepare levels: what the server does ahead of time for a delivered episode.
const (
	LevelNone    = 0 // nothing until it is queued or played
	LevelUsually = 1 // download and render
	LevelAlways  = 2 // the full pipeline: download, render, DAI, transcript, chapters, sponsors
)

// Learned listening thresholds.
const (
	shareWindow  = 10                 // the show's last delivered episodes considered
	shareMin     = 4                  // episodes needed before a show counts
	shareDecay   = 0.85               // weight of each older episode relative to the next newer one
	sharePending = 3 * 24 * time.Hour // an untouched delivery younger than this is not counted yet
	ShareAlways  = 0.8
	ShareUsually = 0.5
)

// PlayShare is the share of a show's recently delivered episodes the person
// queued, started or finished, newest weighing most. Dismissing an episode or
// never touching it counts against; an untouched one delivered in the last
// three days is not counted yet. ok is false with fewer than four episodes.
// exclude leaves one episode out (the new one being decided).
func (s *Store) PlayShare(userID, showID, exclude int64) (share float64, n int, err error) {
	rows, err := s.db.Query(`SELECT ue.state, ue.position, ue.played_at, ue.state_at
		FROM user_episodes ue JOIN episodes e ON e.id = ue.episode_id
		WHERE ue.user_id = ? AND e.show_id = ? AND ue.episode_id != ?
		ORDER BY e.published_at DESC, e.id DESC LIMIT 40`, userID, showID, exclude)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	now := s.now()
	var sum, total float64
	w := 1.0
	for rows.Next() && n < shareWindow {
		var state string
		var pos float64
		var playedAt, stateAt int64
		if err := rows.Scan(&state, &pos, &playedAt, &stateAt); err != nil {
			return 0, 0, err
		}
		engaged := state == "queued" || state == "played" || pos > 0 || playedAt > 0
		if !engaged && state != "dismissed" && now-stateAt < sharePending.Milliseconds() {
			continue // still undecided
		}
		if engaged {
			sum += w
		}
		total += w
		w *= shareDecay
		n++
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	if n == 0 {
		return 0, 0, nil
	}
	return math.Round(sum/total*100) / 100, n, nil
}

// LevelFor is what to prepare for a new episode of a show for a person,
// from their "Prepare new episodes" setting and, on Automatic, their share.
func LevelFor(mode string, share float64, n int) int {
	switch mode {
	case PrepareNever:
		return LevelNone
	case PrepareAlways:
		return LevelAlways
	}
	switch {
	case n < shareMin:
		return LevelNone
	case share >= ShareAlways:
		return LevelAlways
	case share >= ShareUsually:
		return LevelUsually
	}
	return LevelNone
}

// PrepareLevel decides the level for an episode just delivered to a person.
func (s *Store) PrepareLevel(userID, episodeID int64) (int, error) {
	var showID int64
	var mode string
	err := s.db.QueryRow(`SELECT e.show_id, coalesce(sub.prepare, 'auto') FROM episodes e
		LEFT JOIN subscriptions sub ON sub.show_id = e.show_id AND sub.user_id = ?
		WHERE e.id = ?`, userID, episodeID).Scan(&showID, &mode)
	if errors.Is(err, sql.ErrNoRows) {
		return LevelNone, ErrNotFound
	}
	if err != nil {
		return LevelNone, err
	}
	share, n, err := s.PlayShare(userID, showID, episodeID)
	if err != nil {
		return LevelNone, err
	}
	return LevelFor(mode, share, n), nil
}

// SetPrepared records what was prepared ahead for a person's episode.
// It bumps the sync sequence, so devices see it and can download the file.
func (s *Store) SetPrepared(userID, episodeID int64, level int) error {
	return s.tx(func(tx *sql.Tx) error {
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE user_episodes SET prepared = ?, seq = ? WHERE user_id = ? AND episode_id = ?`, level, seq, userID, episodeID)
		return err
	})
}

// AIWanted reports whether anyone has an episode queued, started or played,
// or (with fullPrepare) had it prepared in full ahead of time: only then do
// the AI roles run on it.
func (s *Store) AIWanted(episodeID int64, fullPrepare bool) (bool, error) {
	var ok bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM user_episodes WHERE episode_id = ?
		AND (state IN ('queued', 'played') OR position > 0 OR played_at > 0 OR (? AND prepared >= ?)))`,
		episodeID, fullPrepare, LevelAlways).Scan(&ok)
	return ok, err
}

func validPrepare(mode string) error {
	switch mode {
	case PrepareAuto, PrepareAlways, PrepareNever:
		return nil
	}
	return fmt.Errorf("unknown prepare mode %q", mode)
}

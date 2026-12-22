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

// Why a level was chosen for a delivered episode (Ahead.Reason).
const (
	ReasonSetting  = "setting"  // the show's prepare setting (always or never)
	ReasonLearned  = "learned"  // the learned share decided
	ReasonLearning = "learning" // too few episodes to judge yet: a new person or a new follow
	ReasonNewest   = "newest"   // the learned share says skip, but it is the show's newest episode
)

// Ahead is what to prepare ahead for an episode just delivered to a person.
type Ahead struct {
	Level  int
	Reason string
}

// PrepareAhead decides what to prepare for an episode just delivered to a
// person. On top of LevelFor, with the setting on Automatic:
//
//   - while the share has too few episodes to judge (fewer than four decided
//     ones: no history yet, not a learned "they skip it"), the episode is
//     downloaded and analysed (LevelUsually, ReasonLearning);
//   - the show's newest episode is always downloaded and analysed
//     (LevelUsually, ReasonNewest), even when the share says they skip it.
//
// Never prepares nothing, Always everything; the AI roles still wait for a
// queue or a learned share of 80% or more.
func (s *Store) PrepareAhead(userID, episodeID int64) (Ahead, error) {
	var showID int64
	var mode string
	err := s.db.QueryRow(`SELECT e.show_id, coalesce(sub.prepare, 'auto') FROM episodes e
		LEFT JOIN subscriptions sub ON sub.show_id = e.show_id AND sub.user_id = ?
		WHERE e.id = ?`, userID, episodeID).Scan(&showID, &mode)
	if errors.Is(err, sql.ErrNoRows) {
		return Ahead{LevelNone, ReasonSetting}, ErrNotFound
	}
	if err != nil {
		return Ahead{LevelNone, ReasonSetting}, err
	}
	if mode != PrepareAuto {
		return Ahead{LevelFor(mode, 0, 0), ReasonSetting}, nil
	}
	share, n, err := s.PlayShare(userID, showID, episodeID)
	if err != nil {
		return Ahead{LevelNone, ReasonLearned}, err
	}
	if n < shareMin {
		return Ahead{LevelUsually, ReasonLearning}, nil
	}
	if level := LevelFor(mode, share, n); level > LevelNone {
		return Ahead{level, ReasonLearned}, nil
	}
	newest, err := s.newestEpisode(showID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Ahead{LevelNone, ReasonLearned}, err
	}
	if newest == episodeID {
		return Ahead{LevelUsually, ReasonNewest}, nil
	}
	return Ahead{LevelNone, ReasonLearned}, nil
}

// PrepareLevel is PrepareAhead's level.
func (s *Store) PrepareLevel(userID, episodeID int64) (int, error) {
	a, err := s.PrepareAhead(userID, episodeID)
	return a.Level, err
}

// newestEpisode is a show's newest episode still in its feed.
func (s *Store) newestEpisode(showID int64) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM episodes WHERE show_id = ? AND gone = 0
		ORDER BY published_at DESC, id DESC LIMIT 1`, showID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// NewestToPrepare is the episode to prepare when a person follows a show:
// its newest one, unless their "Prepare new episodes" is Never. ok is false
// when there is nothing to prepare (Never, no subscription, or a show not
// fetched yet: its first fetch delivers the newest episode instead).
func (s *Store) NewestToPrepare(userID, showID int64) (episodeID int64, ok bool, err error) {
	var mode string
	err = s.db.QueryRow(`SELECT prepare FROM subscriptions WHERE user_id = ? AND show_id = ?`, userID, showID).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && mode == PrepareNever) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	id, err := s.newestEpisode(showID)
	if errors.Is(err, ErrNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// SetPrepared records what was prepared ahead for a person's episode. It only
// raises the level, never lowers it, and bumps the sync sequence, so devices
// see it and can download the file.
func (s *Store) SetPrepared(userID, episodeID int64, level int) error {
	return s.tx(func(tx *sql.Tx) error {
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE user_episodes SET prepared = ?, seq = ? WHERE user_id = ? AND episode_id = ? AND prepared < ?`, level, seq, userID, episodeID, level)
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

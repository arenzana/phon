// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// Episode states.
const (
	StateNone      = "none"
	StateInbox     = "inbox"
	StateQueued    = "queued"
	StateSnoozed   = "snoozed"
	StateDismissed = "dismissed"
	StatePlayed    = "played"
)

// Episode is an episode as one user sees it.
type Episode struct {
	ID          int64           `json:"id"`
	ShowID      int64           `json:"show_id"`
	ShowTitle   string          `json:"show_title"`
	Title       string          `json:"title"`
	Description string          `json:"description,omitempty"`
	Link        string          `json:"link,omitempty"`
	PublishedAt int64           `json:"published_at"`
	Duration    float64         `json:"duration"`
	ImageURL    string          `json:"image_url"` // the episode's artwork, or the show's
	Season      int             `json:"season,omitempty"`
	Number      int             `json:"number,omitempty"`
	Kind        string          `json:"kind"`
	HasAudio    bool            `json:"has_audio"`
	Palette     json.RawMessage `json:"palette,omitempty"` // the episode's, or the show's
	Meta        json.RawMessage `json:"meta,omitempty"`
	// Soundbites are the feed's podcast:soundbite on Phon's copy (detail form only).
	Soundbites  []Soundbite `json:"soundbites,omitempty"`
	State       string      `json:"state"`
	SnoozeUntil int64       `json:"snooze_until,omitempty"`
	QueuePos    float64     `json:"queue_pos,omitempty"`
	Position    float64     `json:"position"`
	PositionAt  int64       `json:"position_at,omitempty"`
	PlayedAt    int64       `json:"played_at,omitempty"`
	StateAt     int64       `json:"state_at,omitempty"`
	Seq         int64       `json:"seq,omitempty"`
	// Prepared is what the server did ahead of time: 1 downloaded and
	// rendered, 2 the full pipeline (a device should download it too).
	Prepared int `json:"prepared,omitempty"`
	// SpokenLanguage is the language heard in the audio (Desert Ant Ear),
	// only when it differs from the feed's.
	SpokenLanguage string `json:"spoken_language,omitempty"`
	// ProfanityCount is how many swear words the transcript has; null until
	// there is a transcript.
	ProfanityCount *int `json:"profanity_count"`
}

const episodeCols = `e.id, e.show_id, s.title, e.title, e.description, e.link, e.published_at, e.duration,
	CASE WHEN e.image_url != '' THEN e.image_url ELSE s.image_url END, e.season, e.number, e.kind,
	e.enclosure_url_enc IS NOT NULL, CASE WHEN e.palette != '' THEN e.palette ELSE s.palette END, e.meta,
	coalesce(ue.state, 'none'), coalesce(ue.snooze_until, 0), coalesce(ue.queue_pos, 0), coalesce(ue.position, 0),
	coalesce(ue.position_at, 0), coalesce(ue.played_at, 0), coalesce(ue.state_at, 0), coalesce(ue.seq, 0), coalesce(ue.prepared, 0),
	CASE WHEN e.spoken_language != '' AND lower(substr(e.spoken_language, 1, 2)) != lower(substr(s.language, 1, 2)) THEN e.spoken_language ELSE '' END, e.profanity_count`

const episodeFrom = ` FROM episodes e JOIN shows s ON s.id = e.show_id
	LEFT JOIN user_episodes ue ON ue.episode_id = e.id AND ue.user_id = ?`

func scanEpisode(row interface{ Scan(...any) error }, detail bool) (Episode, error) {
	var e Episode
	var palette, meta string
	err := row.Scan(&e.ID, &e.ShowID, &e.ShowTitle, &e.Title, &e.Description, &e.Link, &e.PublishedAt, &e.Duration,
		&e.ImageURL, &e.Season, &e.Number, &e.Kind, &e.HasAudio, &palette, &meta,
		&e.State, &e.SnoozeUntil, &e.QueuePos, &e.Position, &e.PositionAt, &e.PlayedAt, &e.StateAt, &e.Seq, &e.Prepared, &e.SpokenLanguage, &e.ProfanityCount)
	if err != nil {
		return e, err
	}
	if palette != "" {
		e.Palette = json.RawMessage(palette)
	}
	if detail {
		e.Meta = clientEpisodeMeta(meta)
	} else {
		e.Description, e.Link = "", ""
	}
	return e, nil
}

func (s *Store) episodes(detail bool, query string, args ...any) ([]Episode, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Episode{}
	for rows.Next() {
		e, err := scanEpisode(rows, detail)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Inbox lists a user's untriaged episodes, newest first.
func (s *Store) Inbox(userID int64) ([]Episode, error) {
	return s.episodes(false, `SELECT `+episodeCols+episodeFrom+` WHERE ue.state = 'inbox' ORDER BY e.published_at DESC, e.id DESC`, userID)
}

// Queue lists a user's queue in play order.
func (s *Store) Queue(userID int64) ([]Episode, error) {
	return s.episodes(false, `SELECT `+episodeCols+episodeFrom+` WHERE ue.state = 'queued' ORDER BY ue.queue_pos, e.id`, userID)
}

// Snoozed lists a user's snoozed episodes, soonest first.
func (s *Store) Snoozed(userID int64) ([]Episode, error) {
	return s.episodes(false, `SELECT `+episodeCols+episodeFrom+` WHERE ue.state = 'snoozed' ORDER BY ue.snooze_until`, userID)
}

// ShowEpisodes lists a show's episodes, newest first, for a subscriber.
func (s *Store) ShowEpisodes(userID, showID int64, limit, offset int) ([]Episode, error) {
	return s.episodes(false, `SELECT `+episodeCols+episodeFrom+` WHERE e.show_id = ? AND e.gone = 0
		AND EXISTS (SELECT 1 FROM subscriptions WHERE user_id = ? AND show_id = e.show_id)
		ORDER BY e.published_at DESC, e.id DESC LIMIT ? OFFSET ?`, userID, showID, userID, limit, offset)
}

// canSee: a user may see an episode when they subscribe to its show or have
// any state on it (for example it is still in their Queue after unsubscribing).
const canSee = ` AND (ue.user_id IS NOT NULL OR EXISTS (SELECT 1 FROM subscriptions WHERE user_id = ? AND show_id = e.show_id))`

// EpisodeFor returns one episode with show notes and metadata.
func (s *Store) EpisodeFor(userID, episodeID int64) (Episode, error) {
	e, err := scanEpisode(s.db.QueryRow(`SELECT `+episodeCols+episodeFrom+` WHERE e.id = ?`+canSee, userID, episodeID, userID), true)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	if err == nil {
		e.Soundbites = s.soundbites(e)
	}
	return e, err
}

// Soundbite is a podcast:soundbite: a part the publisher suggests sharing.
type Soundbite struct {
	Start    float64 `json:"start"`
	Duration float64 `json:"duration"`
	Title    string  `json:"title,omitempty"`
}

// soundbites reads the episode's soundbites onto Phon's copy: moved past
// inserted ads when the publisher's times leave them out (publisherShift,
// judged by the duration the feed gives), dropped when they fall outside.
func (s *Store) soundbites(e Episode) []Soundbite {
	var m struct {
		Duration   float64     `json:"duration"`
		Soundbites []Soundbite `json:"soundbites"`
	}
	if json.Unmarshal(e.Meta, &m) != nil || len(m.Soundbites) == 0 {
		return nil
	}
	shift := s.publisherShift(e.ID, m.Duration)
	var out []Soundbite
	for _, b := range m.Soundbites {
		if b.Start < 0 || b.Duration <= 0 || (e.Duration > 0 && b.Start >= e.Duration) {
			continue
		}
		if shift != nil {
			end := shift(b.Start + b.Duration)
			b.Start = shift(b.Start)
			b.Duration = end - b.Start
		}
		b.Duration = math.Min(b.Duration, 300)
		out = append(out, b)
	}
	return out
}

func canSeeTx(tx *sql.Tx, userID, episodeID int64) error {
	var n int
	err := tx.QueryRow(`SELECT count(*) FROM episodes e LEFT JOIN user_episodes ue ON ue.episode_id = e.id AND ue.user_id = ?
		WHERE e.id = ?`+canSee, userID, episodeID, userID).Scan(&n)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func bumpSeq(tx *sql.Tx, userID int64) (int64, error) {
	var seq int64
	err := tx.QueryRow(`UPDATE users SET seq = seq + 1 WHERE id = ? RETURNING seq`, userID).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return seq, err
}

// setStateTx moves an episode to a state for a user. Entering the Queue puts
// it at the end; other states keep nothing of the old queue position.
func setStateTx(tx *sql.Tx, userID, episodeID int64, state string, snoozeUntil, now int64) error {
	seq, err := bumpSeq(tx, userID)
	if err != nil {
		return err
	}
	pos := 0.0
	if state == StateQueued {
		if err := tx.QueryRow(`SELECT coalesce(max(queue_pos), 0) + 1 FROM user_episodes WHERE user_id = ? AND state = 'queued'`, userID).Scan(&pos); err != nil {
			return err
		}
	}
	played := int64(0)
	if state == StatePlayed {
		played = now
	}
	_, err = tx.Exec(`INSERT INTO user_episodes (user_id, episode_id, state, snooze_until, queue_pos, played_at, state_at, seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, episode_id) DO UPDATE SET
			queue_pos = CASE WHEN excluded.state = 'queued' AND state = 'queued' THEN queue_pos ELSE excluded.queue_pos END,
			state = excluded.state, snooze_until = excluded.snooze_until,
			played_at = CASE WHEN excluded.state = 'played' THEN excluded.played_at ELSE played_at END,
			state_at = excluded.state_at, seq = excluded.seq`,
		userID, episodeID, state, snoozeUntil, pos, played, now, seq)
	return err
}

// StateOf is a user's current state for an episode ("none" when there is no
// row): read before a change, for the state-change log line.
func (s *Store) StateOf(userID, episodeID int64) string {
	state := StateNone
	s.db.QueryRow(`SELECT state FROM user_episodes WHERE user_id = ? AND episode_id = ?`, userID, episodeID).Scan(&state)
	return state
}

// SetState triages an episode: queue it, snooze it (until snoozeUntil, Unix
// ms), dismiss it, mark it played, or return it to the Inbox.
func (s *Store) SetState(userID, episodeID int64, state string, snoozeUntil int64) error {
	_, err := s.SetStateAt(userID, episodeID, state, snoozeUntil, 0)
	return err
}

// SetStateAt is SetState with the time the device made the change (Unix ms;
// 0 = now). A change older than the episode's current state is ignored, so
// an offline change sent later cannot undo a newer one from another device
// (or the server's own, such as a snooze ending). It reports whether the
// change was applied.
func (s *Store) SetStateAt(userID, episodeID int64, state string, snoozeUntil, at int64) (bool, error) {
	switch state {
	case StateNone, StateInbox, StateQueued, StateDismissed, StatePlayed:
		snoozeUntil = 0
	case StateSnoozed:
		if snoozeUntil <= s.now() {
			return false, fmt.Errorf("snooze time must be in the future")
		}
	default:
		return false, fmt.Errorf("unknown state %q", state)
	}
	at = s.changeTime(at)
	applied := false
	err := s.tx(func(tx *sql.Tx) error {
		if err := canSeeTx(tx, userID, episodeID); err != nil {
			return err
		}
		var prevAt int64
		err := tx.QueryRow(`SELECT state_at FROM user_episodes WHERE user_id = ? AND episode_id = ?`, userID, episodeID).Scan(&prevAt)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if prevAt > at {
			return nil
		}
		applied = true
		return setStateTx(tx, userID, episodeID, state, snoozeUntil, at)
	})
	return applied && err == nil, err
}

// changeTime is when a client says it made a change (Unix ms): now when it
// says nothing, or when its clock runs more than a minute ahead.
func (s *Store) changeTime(at int64) int64 {
	if now := s.now(); at <= 0 || at > now+60_000 {
		return now
	}
	return at
}

// MoveInQueue places a queued episode directly after another one (after = 0
// puts it first).
func (s *Store) MoveInQueue(userID, episodeID, after int64) error {
	applied, err := s.MoveInQueueAt(userID, episodeID, after, 0, 0)
	if err == nil && !applied {
		return ErrNotFound
	}
	return err
}

// MoveInQueueAt places a queued episode directly after another one (after =
// 0 puts it first), for a move made at time at (Unix ms; 0 = now). It never
// fails because the Queue changed elsewhere meanwhile: when after is no
// longer queued the episode goes directly before before (its other
// neighbour, if given and still queued), else to the end. A move older than
// the episode's last move or its arrival in the Queue, or of an episode no
// longer queued, is ignored. It reports whether the move was applied.
func (s *Store) MoveInQueueAt(userID, episodeID, after, before, at int64) (bool, error) {
	at = s.changeTime(at)
	applied := false
	err := s.tx(func(tx *sql.Tx) error {
		var stateAt, queueAt int64
		err := tx.QueryRow(`SELECT state_at, queue_at FROM user_episodes WHERE user_id = ? AND episode_id = ? AND state = 'queued'`,
			userID, episodeID).Scan(&stateAt, &queueAt)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // removed from the Queue elsewhere
		}
		if err != nil {
			return err
		}
		if max(stateAt, queueAt) > at {
			return nil
		}
		// queuedPos is a neighbour's place, if it is still queued.
		queuedPos := func(id int64) (float64, bool, error) {
			if id == 0 || id == episodeID {
				return 0, false, nil
			}
			var p float64
			err := tx.QueryRow(`SELECT queue_pos FROM user_episodes WHERE user_id = ? AND episode_id = ? AND state = 'queued'`, userID, id).Scan(&p)
			if errors.Is(err, sql.ErrNoRows) {
				return 0, false, nil
			}
			return p, err == nil, err
		}
		// bound is the closest other queued place below (or above) p.
		bound := func(p float64, below bool) (float64, bool, error) {
			q := `SELECT queue_pos FROM user_episodes WHERE user_id = ? AND state = 'queued' AND episode_id != ? AND queue_pos > ? ORDER BY queue_pos LIMIT 1`
			if below {
				q = `SELECT queue_pos FROM user_episodes WHERE user_id = ? AND state = 'queued' AND episode_id != ? AND queue_pos < ? ORDER BY queue_pos DESC LIMIT 1`
			}
			var b float64
			err := tx.QueryRow(q, userID, episodeID, p).Scan(&b)
			if errors.Is(err, sql.ErrNoRows) {
				return 0, false, nil
			}
			return b, err == nil, err
		}
		var prev, next float64 // the new place's neighbours (0 = none)
		var hasPrev, hasNext bool
		afterPos, afterOK, err := queuedPos(after)
		if err != nil {
			return err
		}
		beforePos, beforeOK, err := queuedPos(before)
		if err != nil {
			return err
		}
		switch {
		case after == 0: // first
			if next, hasNext, err = bound(0, false); err != nil {
				return err
			}
		case afterOK:
			prev, hasPrev = afterPos, true
			if next, hasNext, err = bound(afterPos, false); err != nil {
				return err
			}
		case beforeOK:
			next, hasNext = beforePos, true
			if prev, hasPrev, err = bound(beforePos, true); err != nil {
				return err
			}
		default: // both neighbours gone: the end
			if prev, hasPrev, err = bound(math.Inf(1), true); err != nil {
				return err
			}
		}
		var pos float64
		switch {
		case hasPrev && hasNext:
			pos = (prev + next) / 2
		case hasNext:
			pos = next / 2
		case hasPrev:
			pos = prev + 1
		default:
			pos = 1
		}
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE user_episodes SET queue_pos = ?, queue_at = ?, seq = ? WHERE user_id = ? AND episode_id = ?`,
			pos, at, seq, userID, episodeID); err != nil {
			return err
		}
		applied = true
		// Halving positions eventually runs out of float precision: renumber when a gap gets tiny.
		if (hasPrev && pos-prev < 1e-6) || (hasNext && next-pos < 1e-6) || pos < 1e-6 {
			_, err = tx.Exec(`UPDATE user_episodes SET queue_pos = r.n, seq = ? FROM
				(SELECT episode_id AS id, row_number() OVER (ORDER BY queue_pos, episode_id) AS n FROM user_episodes WHERE user_id = ? AND state = 'queued') r
				WHERE user_episodes.user_id = ? AND user_episodes.episode_id = r.id`, seq, userID, userID)
		}
		return err
	})
	return applied && err == nil, err
}

// SetPosition records where a user is in an episode. at is when the device
// recorded it (Unix ms): an older report never overwrites a newer one, so two
// devices syncing out of order converge on the latest listening position.
// It reports whether the position was applied.
func (s *Store) SetPosition(userID, episodeID int64, position float64, at int64) (bool, error) {
	if position < 0 {
		position = 0
	}
	at = s.changeTime(at)
	applied := false
	err := s.tx(func(tx *sql.Tx) error {
		if err := canSeeTx(tx, userID, episodeID); err != nil {
			return err
		}
		var prevAt int64
		err := tx.QueryRow(`SELECT position_at FROM user_episodes WHERE user_id = ? AND episode_id = ?`, userID, episodeID).Scan(&prevAt)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if prevAt > at {
			return nil
		}
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO user_episodes (user_id, episode_id, position, position_at, seq) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(user_id, episode_id) DO UPDATE SET position = excluded.position, position_at = excluded.position_at, seq = excluded.seq`,
			userID, episodeID, position, at, seq)
		applied = err == nil
		return err
	})
	return applied, err
}

// WakeSnoozed returns snoozed episodes whose time has come to the Inbox and
// reports the users affected.
func (s *Store) WakeSnoozed() ([]int64, error) {
	now := s.now()
	var users []int64
	err := s.tx(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT user_id, episode_id FROM user_episodes WHERE state = 'snoozed' AND snooze_until <= ?`, now)
		if err != nil {
			return err
		}
		type pair struct{ u, e int64 }
		var due []pair
		for rows.Next() {
			var p pair
			if err := rows.Scan(&p.u, &p.e); err != nil {
				rows.Close()
				return err
			}
			due = append(due, p)
		}
		rows.Close()
		seen := map[int64]bool{}
		for _, p := range due {
			if err := setStateTx(tx, p.u, p.e, StateInbox, 0, now); err != nil {
				return err
			}
			if !seen[p.u] {
				seen[p.u] = true
				users = append(users, p.u)
			}
		}
		return rows.Err()
	})
	return users, err
}

// Changes is what changed for a user since a sync cursor.
type Changes struct {
	Seq       int64      `json:"seq"`      // pass back as ?since= next time
	Episodes  []Episode  `json:"episodes"` // every episode whose state or position changed
	ShowIDs   []int64    `json:"show_ids"` // the complete current set of subscriptions
	Shows     []Show     `json:"shows"`    // subscriptions that changed
	SkipRules []SkipRule `json:"skip_rules"`
	Choices   []Choice   `json:"chapter_choices"`
	Bookmarks []Bookmark `json:"bookmarks"` // added, and deleted (deleted: true)
}

// Sync returns everything of a user's that changed after cursor since.
func (s *Store) Sync(userID, since int64) (Changes, error) {
	var c Changes
	if err := s.db.QueryRow(`SELECT seq FROM users WHERE id = ?`, userID).Scan(&c.Seq); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return c, ErrNotFound
		}
		return c, err
	}
	var err error
	if c.Episodes, err = s.episodes(false, `SELECT `+episodeCols+episodeFrom+` WHERE ue.seq > ? ORDER BY ue.seq`, userID, since); err != nil {
		return c, err
	}
	lib, err := s.Library(userID)
	if err != nil {
		return c, err
	}
	c.ShowIDs = make([]int64, 0, len(lib))
	changed := map[int64]bool{}
	rows, err := s.db.Query(`SELECT show_id FROM subscriptions WHERE user_id = ? AND seq > ?`, userID, since)
	if err != nil {
		return c, err
	}
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		changed[id] = true
	}
	rows.Close()
	c.Shows = []Show{}
	for _, sh := range lib {
		c.ShowIDs = append(c.ShowIDs, sh.ID)
		if changed[sh.ID] {
			c.Shows = append(c.Shows, sh)
		}
	}
	if c.SkipRules, err = s.skipRules(`user_id = ? AND seq > ?`, userID, since); err != nil {
		return c, err
	}
	if c.Choices, err = s.choices(userID, since); err != nil {
		return c, err
	}
	c.Bookmarks, err = s.bookmarks(`b.user_id = ? AND b.seq > ? ORDER BY b.seq`, userID, since)
	return c, err
}

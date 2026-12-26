// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"errors"
	"strconv"
)

// The App Review demo account: one ordinary user, remembered by id in kv,
// that is put back into a known state every night (see internal/appreview).

const demoUserKey = "appreview.user"

// DemoUser returns the demo account's id, or 0 when there is none (never
// set up, or deleted by an admin).
func (s *Store) DemoUser() (int64, error) {
	v, err := s.GetKV(demoUserKey)
	if err != nil || v == "" {
		return 0, err
	}
	id, _ := strconv.ParseInt(v, 10, 64)
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM users WHERE id = ?`, id).Scan(&n); err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	return id, nil
}

// SetDemoUser remembers id as the demo account.
func (s *Store) SetDemoUser(id int64) error {
	return s.SetKV(demoUserKey, strconv.FormatInt(id, 10))
}

// DemoReset is what ResetDemoUser did.
type DemoReset struct {
	Shows     int     `json:"shows"`
	Queued    []int64 `json:"queued"`    // episodes put in the Queue, for audio preparation
	Inbox     int     `json:"inbox"`     // episodes put in the Inbox
	Unfetched int     `json:"unfetched"` // shows never fetched yet: run the reset again after their first fetch
}

// ResetDemoUser wipes a user's own state (positions, Inbox, Queue, history,
// rules, settings, AI keys, push endpoints, debug log) and subscribes them to
// exactly showIDs. For each show that has episodes, the newest is put in the
// Queue and the next newest in the Inbox; a show not fetched yet seeds its
// newest episode into the Inbox at its first fetch. Sessions are kept, so a
// reviewer who is signed in stays signed in.
func (s *Store) ResetDemoUser(userID int64, showIDs []int64) (DemoReset, error) {
	var out DemoReset
	now := s.now()
	err := s.tx(func(tx *sql.Tx) error {
		out = DemoReset{Queued: []int64{}}
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM users WHERE id = ?`, userID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		for _, q := range []string{
			// Reset, not deleted: sync only reports rows by seq, so a deleted
			// row would stay in the reviewer's app until a full resync.
			`UPDATE user_episodes SET state = 'none', position = 0, position_at = 0, played_at = 0, queue_pos = 0,
				seq = (SELECT seq + 1 FROM users WHERE id = user_episodes.user_id) WHERE user_id = ?`,
			`DELETE FROM subscriptions WHERE user_id = ?`,
			`DELETE FROM skip_rules WHERE user_id = ?`,
			`DELETE FROM chapter_choices WHERE user_id = ?`,
			`DELETE FROM push_subscriptions WHERE user_id = ?`,
			`DELETE FROM debug_events WHERE user_id = ?`,
			`DELETE FROM listen_spans WHERE user_id = ?`,
			`DELETE FROM listen_days WHERE user_id = ?`,
			`DELETE FROM listen_episodes WHERE user_id = ?`,
			`DELETE FROM ai_keys WHERE owner = ?`,
			`UPDATE users SET theme = 'system', accent = '', icon = 'dark', settings = '{}', settings_times = '{}' WHERE id = ?`,
		} {
			if _, err := tx.Exec(q, userID); err != nil {
				return err
			}
		}
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		for _, show := range showIDs {
			var fetched, tried int64
			if err := tx.QueryRow(`SELECT last_ok_at, last_fetch_at FROM shows WHERE id = ?`, show).Scan(&fetched, &tried); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				return err
			}
			if _, err := tx.Exec(`INSERT INTO subscriptions (user_id, show_id, seed, created_at, seq) VALUES (?, ?, ?, ?, ?)`,
				userID, show, b2i(fetched == 0), now, seq); err != nil {
				return err
			}
			out.Shows++
			rows, err := tx.Query(`SELECT id FROM episodes WHERE show_id = ? AND gone = 0 ORDER BY published_at DESC, id DESC LIMIT 2`, show)
			if err != nil {
				return err
			}
			var eps []int64
			for rows.Next() {
				var id int64
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				eps = append(eps, id)
			}
			rows.Close()
			if len(eps) == 0 {
				if tried == 0 {
					out.Unfetched++
				}
				continue
			}
			if err := setStateTx(tx, userID, eps[0], StateQueued, 0, now); err != nil {
				return err
			}
			out.Queued = append(out.Queued, eps[0])
			if len(eps) > 1 {
				if err := setStateTx(tx, userID, eps[1], StateInbox, 0, now); err != nil {
					return err
				}
				out.Inbox++
			}
		}
		return nil
	})
	return out, err
}

// DeleteSessions signs a user out everywhere.
func (s *Store) DeleteSessions(userID int64) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

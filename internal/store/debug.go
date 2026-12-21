// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"time"
)

// DebugEvent is one client-side event from the debug log.
type DebugEvent struct {
	ID         int64           `json:"id,omitempty"`
	UserID     int64           `json:"user_id,omitempty"`
	At         int64           `json:"t"`
	ReceivedAt int64           `json:"received_at,omitempty"`
	Device     string          `json:"device,omitempty"`
	Kind       string          `json:"kind"`
	EpisodeID  int64           `json:"episode_id,omitempty"`
	UA         string          `json:"ua,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

// DebugPerUser caps how many events one user keeps; the oldest go first.
const DebugPerUser = 50_000

// AddDebugEvents stores a batch for a user.
func (s *Store) AddDebugEvents(userID int64, events []DebugEvent) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	stmt, err := tx.Prepare(`INSERT INTO debug_events (user_id, at, received_at, device, kind, episode_id, ua, data) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, e := range events {
		var ep any
		if e.EpisodeID > 0 {
			ep = e.EpisodeID
		}
		data := string(e.Data)
		if data == "" || data == "null" {
			data = "{}"
		}
		if _, err := stmt.Exec(userID, e.At, now, e.Device, e.Kind, ep, e.UA, data); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM debug_events WHERE user_id = ? AND id <= (
		SELECT id FROM debug_events WHERE user_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?)`, userID, userID, DebugPerUser); err != nil {
		return err
	}
	return tx.Commit()
}

// DebugFilter narrows a read of the log.
type DebugFilter struct {
	UserID int64  // 0 = everyone
	Since  int64  // client time, ms
	Kind   string // prefix, e.g. "audio." ; "" = all
	Limit  int
}

// DebugEvents returns events oldest first, calling fn for each so a large
// log streams instead of building up in memory.
func (s *Store) DebugEvents(f DebugFilter, fn func(DebugEvent) error) error {
	if f.Limit <= 0 || f.Limit > 200_000 {
		f.Limit = 200_000
	}
	rows, err := s.db.Query(`SELECT id, user_id, at, received_at, device, kind, COALESCE(episode_id, 0), ua, data FROM debug_events
		WHERE (? = 0 OR user_id = ?) AND at >= ? AND (? = '' OR kind LIKE ? || '%')
		ORDER BY at, id LIMIT ?`, f.UserID, f.UserID, f.Since, f.Kind, f.Kind, f.Limit)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e DebugEvent
		var data string
		if err := rows.Scan(&e.ID, &e.UserID, &e.At, &e.ReceivedAt, &e.Device, &e.Kind, &e.EpisodeID, &e.UA, &data); err != nil {
			return err
		}
		e.Data = json.RawMessage(data)
		if err := fn(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

// PruneDebugEvents drops events received before the cut-off.
func (s *Store) PruneDebugEvents(before time.Time) error {
	_, err := s.db.Exec(`DELETE FROM debug_events WHERE received_at < ?`, before.UnixMilli())
	return err
}

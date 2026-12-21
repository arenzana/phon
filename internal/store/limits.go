// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Limits are the admin's caps. Zero means no limit.
//
// At the caps: total storage removes the oldest played episodes first; a
// user's storage stops new downloads for that user; AI spend pauses AI jobs
// until next month (feed transcripts keep working); users on their own key
// are not counted.
type Limits struct {
	StorageBytes      int64 `json:"storage_bytes"`        // all audio on the server
	UserStorageBytes  int64 `json:"user_storage_bytes"`   // default per user
	AIMonthMicros     int64 `json:"ai_month_micros"`      // server-wide monthly AI spend, millionths of a US dollar
	UserAIMonthMicros int64 `json:"user_ai_month_micros"` // default per user
	// AIProviderMonthMicros optionally caps one provider's monthly spend
	// within the server-wide limit (provider id -> micros; absent: no cap).
	AIProviderMonthMicros map[string]int64 `json:"ai_provider_month_micros,omitempty"`
}

const limitsKey = "limits"

func (s *Store) Limits() (Limits, error) {
	var l Limits
	v, err := s.GetKV(limitsKey)
	if errors.Is(err, ErrNotFound) || v == "" {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	return l, json.Unmarshal([]byte(v), &l)
}

func (s *Store) SetLimits(l Limits) error {
	if l.StorageBytes < 0 || l.UserStorageBytes < 0 || l.AIMonthMicros < 0 || l.UserAIMonthMicros < 0 {
		return errors.New("limits cannot be negative")
	}
	for p, v := range l.AIProviderMonthMicros {
		switch {
		case v < 0:
			return errors.New("limits cannot be negative")
		case v == 0:
			delete(l.AIProviderMonthMicros, p) // 0: no limit of its own
		case !AIProviders[p]:
			return fmt.Errorf("unknown provider %q", p)
		}
	}
	b, _ := json.Marshal(l)
	return s.SetKV(limitsKey, string(b))
}

// SetUserLimits overrides the per-user defaults for one user: -1 uses the
// server default, 0 means no limit.
func (s *Store) SetUserLimits(userID, storageBytes, aiMonthMicros int64) error {
	if storageBytes < -1 || aiMonthMicros < -1 {
		return errors.New("a limit is -1 (server default), 0 (none) or a positive amount")
	}
	res, err := s.db.Exec(`UPDATE users SET storage_limit = ?, ai_limit_micros = ? WHERE id = ?`, storageBytes, aiMonthMicros, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UserLimits returns the caps that apply to a user (0 = none).
func (s *Store) UserLimits(userID int64) (storageBytes, aiMonthMicros int64, err error) {
	l, err := s.Limits()
	if err != nil {
		return 0, 0, err
	}
	err = s.db.QueryRow(`SELECT storage_limit, ai_limit_micros FROM users WHERE id = ?`, userID).Scan(&storageBytes, &aiMonthMicros)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrNotFound
	}
	if storageBytes < 0 {
		storageBytes = l.UserStorageBytes
	}
	if aiMonthMicros < 0 {
		aiMonthMicros = l.UserAIMonthMicros
	}
	return storageBytes, aiMonthMicros, err
}

func (s *Store) month() string { return time.UnixMilli(s.now()).UTC().Format("2006-01") }

// RecordAIUsage adds one call to this month's spend. userID 0 is work done
// for everyone (a shared transcript, say).
func (s *Store) RecordAIUsage(userID int64, provider, role string, ownKey bool, units, costMicros int64) error {
	_, err := s.db.Exec(`INSERT INTO ai_usage (month, user_id, provider, role, own_key, calls, units, cost_micros) VALUES (?, ?, ?, ?, ?, 1, ?, ?)
		ON CONFLICT(month, user_id, provider, role, own_key) DO UPDATE SET calls = calls + 1, units = units + excluded.units,
			cost_micros = cost_micros + excluded.cost_micros`, s.month(), userID, provider, role, b2i(ownKey), units, costMicros)
	return err
}

// ErrAIPaused means a spend limit has been reached for this month.
var ErrAIPaused = errors.New("AI is paused until next month: the spend limit was reached")

// AIAllowed resolves the model for a role and checks the spend limits. A user
// on their own key is never limited. ErrNotFound: the role is not configured.
func (s *Store) AIAllowed(userID int64, role string) (AIChoice, error) {
	c, err := s.ResolveAI(userID, role)
	if err != nil || c.UserKey {
		return c, err
	}
	l, err := s.Limits()
	if err != nil {
		return c, err
	}
	var total, mine int64
	if err := s.db.QueryRow(`SELECT coalesce(sum(cost_micros), 0), coalesce(sum(cost_micros) FILTER (WHERE user_id = ? AND user_id != 0), 0)
		FROM ai_usage WHERE month = ? AND own_key = 0`, userID, s.month()).Scan(&total, &mine); err != nil {
		return c, err
	}
	if l.AIMonthMicros > 0 && total >= l.AIMonthMicros {
		return c, ErrAIPaused
	}
	if userID != 0 {
		_, cap, err := s.UserLimits(userID)
		if err != nil {
			return c, err
		}
		if cap > 0 && mine >= cap {
			return c, ErrAIPaused
		}
	}
	return c, nil
}

// AIUsage is a month's spend for one provider and role.
type AIUsage struct {
	Provider   string `json:"provider"`
	Role       string `json:"role"`
	Calls      int64  `json:"calls"`
	Units      int64  `json:"units"`
	CostMicros int64  `json:"cost_micros"`
	OwnKey     bool   `json:"own_key"`
}

// AIUsageThisMonth lists spend by provider and role: everyone's on the
// server's keys when userID is 0, otherwise that user's (own keys included).
func (s *Store) AIUsageThisMonth(userID int64) ([]AIUsage, error) {
	q := `SELECT provider, role, sum(calls), sum(units), sum(cost_micros), own_key FROM ai_usage WHERE month = ?`
	args := []any{s.month()}
	if userID == 0 {
		q += ` AND own_key = 0`
	} else {
		q += ` AND user_id = ?`
		args = append(args, userID)
	}
	rows, err := s.db.Query(q+` GROUP BY provider, role, own_key ORDER BY provider, role`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AIUsage{}
	for rows.Next() {
		var u AIUsage
		if err := rows.Scan(&u.Provider, &u.Role, &u.Calls, &u.Units, &u.CostMicros, &u.OwnKey); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// PersonEpisodes lists the episodes a person appears in, across the shows the
// user follows, newest first.
func (s *Store) PersonEpisodes(userID int64, name string, limit int) ([]Episode, error) {
	rows, err := s.db.Query(`SELECT DISTINCT p.episode_id FROM episode_people p
		JOIN subscriptions sub ON sub.show_id = p.show_id AND sub.user_id = ?
		JOIN episodes e ON e.id = p.episode_id
		WHERE p.name_key = ? ORDER BY e.published_at DESC LIMIT ?`, userID, NameKey(name), limit)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []Episode{}
	for _, id := range ids {
		e, err := s.EpisodeFor(userID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

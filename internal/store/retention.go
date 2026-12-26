// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"time"
)

// Retention: how long rows that only grow are kept. Run by the hourly housekeeping job.
const (
	keepVozCalls      = 400 * 24 * time.Hour // a licence month is counted from these: a year and a bit
	keepDeviceResults = 400 * 24 * time.Hour
	keepDeviceDays    = 60 * 24 * time.Hour // PrimaryDevice looks back 30 days
	keepIdleDevices   = 180 * 24 * time.Hour
	keepDeadPush      = 30 * 24 * time.Hour
	keepOldCodes      = 90 * 24 * time.Hour
)

// PruneGrowth deletes old rows of the tables that otherwise grow forever.
func (s *Store) PruneGrowth() error {
	now := time.UnixMilli(s.now())
	cut := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	day := func(d time.Duration) string { return now.Add(-d).UTC().Format("2006-01-02") }
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM voz_calls WHERE at < ?`, []any{cut(keepVozCalls)}},
		// Raw listening spans; the daily summaries stay (docs/api.md, Retention).
		{`DELETE FROM listen_spans WHERE ended_at < ?`, []any{cut(keepListenSpans)}},
		{`DELETE FROM ai_device_results WHERE at < ?`, []any{cut(keepDeviceResults)}},
		{`DELETE FROM client_device_days WHERE day < ?`, []any{day(keepDeviceDays)}},
		{`DELETE FROM client_devices WHERE last_seen < ?`, []any{cut(keepIdleDevices)}},
		// Web push endpoints that keep failing and have not worked for a month.
		{`DELETE FROM push_subscriptions WHERE fail_count >= 10 AND max(last_ok_at, created_at) < ?`, []any{cut(keepDeadPush)}},
		// Invites never used, and access codes revoked or expired, months ago.
		{`DELETE FROM invites WHERE used_at = 0 AND expires_at < ?`, []any{cut(keepOldCodes)}},
		{`DELETE FROM access_codes WHERE (revoked_at > 0 AND revoked_at < ?) OR (expires_at > 0 AND expires_at < ?)`, []any{cut(keepOldCodes), cut(keepOldCodes)}},
	} {
		if _, err := s.db.Exec(q.sql, q.args...); err != nil {
			return err
		}
	}
	return nil
}

// StaleRendition is a rendition nobody has played for a long time.
type StaleRendition struct {
	ID   int64
	Path string
}

// StaleRenditions lists ready renditions not used since before, other than
// those of episodes in someone's Queue: they are rendered again if wanted.
// This runs whether or not the admin set a storage cap.
func (s *Store) StaleRenditions(before time.Time, limit int) ([]StaleRendition, error) {
	rows, err := s.db.Query(`SELECT r.id, r.path FROM renditions r
		WHERE r.last_used_at < ? AND r.status IN ('ready', 'failed')
		AND NOT EXISTS (SELECT 1 FROM user_episodes ue WHERE ue.episode_id = r.episode_id AND ue.state = 'queued')
		ORDER BY r.last_used_at LIMIT ?`, before.UnixMilli(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StaleRendition
	for rows.Next() {
		var r StaleRendition
		if err := rows.Scan(&r.ID, &r.Path); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ForgetRendition deletes one rendition row (its file is the caller's).
func (s *Store) ForgetRendition(id int64) error {
	_, err := s.db.Exec(`DELETE FROM renditions WHERE id = ?`, id)
	return err
}

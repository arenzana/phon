// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"errors"
	"net/url"
)

// PushSubscription is one browser's Web Push endpoint.
type PushSubscription struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"-"`
	Endpoint  string `json:"-"` // a capability URL: never log it
	P256dh    string `json:"-"`
	Auth      string `json:"-"`
	Device    string `json:"device"`
	CreatedAt int64  `json:"created_at"`
}

// PutPushSubscription registers (or re-registers) an endpoint for a user.
func (s *Store) PutPushSubscription(userID int64, endpoint, p256dh, auth, device string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || p256dh == "" || auth == "" || len(endpoint) > 2048 {
		return errors.New("not a push subscription")
	}
	if len(device) > 80 {
		device = device[:80]
	}
	_, err = s.db.Exec(`INSERT INTO push_subscriptions (user_id, endpoint_key, endpoint_enc, p256dh, auth, device, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(endpoint_key) DO UPDATE SET user_id = excluded.user_id, endpoint_enc = excluded.endpoint_enc, p256dh = excluded.p256dh,
			auth = excluded.auth, device = excluded.device, fail_count = 0`,
		userID, HashKey(endpoint), s.seal(endpoint), p256dh, auth, device, s.now())
	return err
}

// DeletePushSubscription removes a user's endpoint (the browser unsubscribed).
func (s *Store) DeletePushSubscription(userID int64, endpoint string) error {
	_, err := s.db.Exec(`DELETE FROM push_subscriptions WHERE user_id = ? AND endpoint_key = ?`, userID, HashKey(endpoint))
	return err
}

// PushSubscriptions lists a user's endpoints.
func (s *Store) PushSubscriptions(userID int64) ([]PushSubscription, error) {
	rows, err := s.db.Query(`SELECT id, user_id, endpoint_enc, p256dh, auth, device, created_at FROM push_subscriptions WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PushSubscription{}
	for rows.Next() {
		var p PushSubscription
		var enc []byte
		if err := rows.Scan(&p.ID, &p.UserID, &enc, &p.P256dh, &p.Auth, &p.Device, &p.CreatedAt); err != nil {
			return nil, err
		}
		if p.Endpoint, err = s.open(enc); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PushResult records a delivery: success resets the failure count; a gone
// endpoint (404 or 410 from the push service) is removed.
func (s *Store) PushResult(id int64, ok, gone bool) error {
	switch {
	case gone:
		_, err := s.db.Exec(`DELETE FROM push_subscriptions WHERE id = ?`, id)
		return err
	case ok:
		_, err := s.db.Exec(`UPDATE push_subscriptions SET fail_count = 0, last_ok_at = ? WHERE id = ?`, s.now(), id)
		return err
	}
	_, err := s.db.Exec(`UPDATE push_subscriptions SET fail_count = fail_count + 1 WHERE id = ?`, id)
	return err
}

// NotifyUsers returns, of the given users, those who want notifications for a show.
func (s *Store) NotifyUsers(showID int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT user_id FROM subscriptions WHERE show_id = ? AND notify = 1`, showID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

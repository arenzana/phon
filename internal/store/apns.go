// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/hex"
	"errors"
	"phon/internal/push/pushcrypto"
	"strings"
)

// APNsDevice is one native app install that can receive Apple push notifications.
type APNsDevice struct {
	ID          int64  `json:"id"`
	UserID      int64  `json:"-"`
	Token       string `json:"-"` // a capability: never log it
	Environment string `json:"environment"`
	BundleID    string `json:"bundle_id"`
	Device      string `json:"device"`
	Platform    string `json:"platform"`
	CreatedAt   int64  `json:"created_at"`
	// PushKey is the device's X25519 public key for the push relay; alerts
	// are sealed to it. Nil for app builds that do not send one.
	PushKey   []byte `json:"-"`
	PushKeyID string `json:"-"`
	Encrypted bool   `json:"encrypted"`
}

// ErrBadDevice is returned for a malformed device registration.
var ErrBadDevice = errors.New("not a valid device registration")

// PutAPNsDevice registers (or re-registers) a device token. A token that was
// registered by another user moves to this one (the device signed in again).
// pushKey (32 bytes, already validated) replaces the stored key; nil keeps it.
func (s *Store) PutAPNsDevice(userID int64, token, environment, bundleID, device, platform string, pushKey []byte) error {
	token = strings.ToLower(strings.TrimSpace(token))
	if b, err := hex.DecodeString(token); err != nil || len(b) < 16 || len(b) > 100 {
		return ErrBadDevice
	}
	if environment != "sandbox" && environment != "production" {
		return ErrBadDevice
	}
	if platform == "" {
		platform = "ios"
	}
	if platform != "ios" && platform != "ipados" && platform != "macos" {
		return ErrBadDevice
	}
	if len(device) > 80 {
		device = device[:80]
	}
	if len(bundleID) > 120 {
		return ErrBadDevice
	}
	if pushKey != nil && len(pushKey) != 32 {
		return ErrBadDevice
	}
	var key, keyID any
	if pushKey != nil {
		key, keyID = pushKey, pushcrypto.KeyID(pushKey)
	}
	_, err := s.db.Exec(`INSERT INTO apns_devices (user_id, token_key, token_enc, environment, bundle_id, device, platform, created_at, push_key, push_key_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(token_key) DO UPDATE SET user_id = excluded.user_id, environment = excluded.environment, bundle_id = excluded.bundle_id,
			device = excluded.device, platform = excluded.platform, fail_count = 0,
			push_key = COALESCE(excluded.push_key, push_key), push_key_id = COALESCE(excluded.push_key_id, push_key_id)`,
		userID, HashKey(token), s.seal(token), environment, bundleID, device, platform, s.now(), key, keyID)
	return err
}

// DeleteAPNsDevice removes a user's device token (the app signed out).
func (s *Store) DeleteAPNsDevice(userID int64, token string) error {
	_, err := s.db.Exec(`DELETE FROM apns_devices WHERE user_id = ? AND token_key = ?`, userID, HashKey(strings.ToLower(strings.TrimSpace(token))))
	return err
}

// APNsDevices lists a user's native devices.
func (s *Store) APNsDevices(userID int64) ([]APNsDevice, error) {
	rows, err := s.db.Query(`SELECT id, user_id, token_enc, environment, bundle_id, device, platform, created_at, push_key, COALESCE(push_key_id, '')
		FROM apns_devices WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APNsDevice{}
	for rows.Next() {
		var d APNsDevice
		var enc []byte
		if err := rows.Scan(&d.ID, &d.UserID, &enc, &d.Environment, &d.BundleID, &d.Device, &d.Platform, &d.CreatedAt, &d.PushKey, &d.PushKeyID); err != nil {
			return nil, err
		}
		d.Encrypted = len(d.PushKey) == 32
		if d.Token, err = s.open(enc); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// APNsResult records a delivery: success resets the failure count; a token
// APNs no longer accepts (410, BadDeviceToken, Unregistered) is removed.
func (s *Store) APNsResult(id int64, ok, gone bool) error {
	switch {
	case gone:
		_, err := s.db.Exec(`DELETE FROM apns_devices WHERE id = ?`, id)
		return err
	case ok:
		_, err := s.db.Exec(`UPDATE apns_devices SET fail_count = 0, last_ok_at = ? WHERE id = ?`, s.now(), id)
		return err
	}
	_, err := s.db.Exec(`UPDATE apns_devices SET fail_count = fail_count + 1 WHERE id = ?`, id)
	return err
}

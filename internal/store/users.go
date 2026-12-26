// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// User is an account.
type User struct {
	ID        int64           `json:"id"`
	Name      string          `json:"name"`
	IsAdmin   bool            `json:"is_admin"`
	Theme     string          `json:"theme"`  // paper | snow | night | slate | system
	Accent    string          `json:"accent"` // "#rrggbb" or "" for the app default
	Icon      string          `json:"icon"`   // app icon, see Icons
	Settings  json.RawMessage `json:"settings"`
	Seq       int64           `json:"seq"`
	CreatedAt int64           `json:"created_at"`
}

// Themes a user can choose.
var Themes = map[string]bool{"paper": true, "snow": true, "night": true, "slate": true, "system": true}

// Icons are the app icons a user can pick.
var Icons = map[string]bool{"dark": true, "light": true}

var hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// CreateUser adds an account. Sign-up goes through the auth package; this is
// the primitive it and the tests use.
func (s *Store) CreateUser(name string, admin bool) (int64, error) {
	handle := make([]byte, 32)
	if _, err := rand.Read(handle); err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`INSERT INTO users (id, name, handle, is_admin, created_at) VALUES (`+newUserID+`, ?, ?, ?, ?)`, name, handle, b2i(admin), s.now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) User(id int64) (User, error) {
	var u User
	var settings string
	err := s.db.QueryRow(`SELECT id, name, is_admin, theme, accent, icon, settings, seq, created_at FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.Name, &u.IsAdmin, &u.Theme, &u.Accent, &u.Icon, &settings, &u.Seq, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.Settings = json.RawMessage(settings)
	return u, err
}

// UserPatch changes profile fields; nil fields are left alone.
type UserPatch struct {
	Name     *string          `json:"name"`
	Theme    *string          `json:"theme"`
	Accent   *string          `json:"accent"`
	Icon     *string          `json:"icon"`
	Settings *json.RawMessage `json:"settings"` // replaces the whole settings object (older clients)
	// SettingsPatch merges key by key (see mergeSettings); SettingsAt is when
	// the device made the change (ms; 0 = now). Use these, not Settings.
	SettingsPatch *json.RawMessage `json:"settings_patch"`
	SettingsAt    int64            `json:"settings_at"`
}

func (s *Store) UpdateUser(id int64, p UserPatch) error {
	return s.tx(func(tx *sql.Tx) error {
		if p.Name != nil {
			// As at sign-up: trimmed, 1 to 64 characters, no control characters.
			name := strings.TrimSpace(*p.Name)
			n := utf8.RuneCountInString(name)
			if n == 0 || n > 64 || strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f || r == utf8.RuneError }) {
				return fmt.Errorf("name must be 1 to 64 characters")
			}
			if _, err := tx.Exec(`UPDATE users SET name = ? WHERE id = ?`, name, id); err != nil {
				return err
			}
		}
		if p.Theme != nil {
			if !Themes[*p.Theme] {
				return fmt.Errorf("unknown theme %q", *p.Theme)
			}
			if _, err := tx.Exec(`UPDATE users SET theme = ? WHERE id = ?`, *p.Theme, id); err != nil {
				return err
			}
		}
		if p.Accent != nil {
			if *p.Accent != "" && !hexColour.MatchString(*p.Accent) {
				return fmt.Errorf("accent must be a colour like #f28c28")
			}
			if _, err := tx.Exec(`UPDATE users SET accent = ? WHERE id = ?`, *p.Accent, id); err != nil {
				return err
			}
		}
		if p.Icon != nil {
			if !Icons[*p.Icon] {
				return fmt.Errorf("unknown app icon %q", *p.Icon)
			}
			if _, err := tx.Exec(`UPDATE users SET icon = ? WHERE id = ?`, *p.Icon, id); err != nil {
				return err
			}
		}
		if p.Settings != nil || p.SettingsPatch != nil {
			if err := s.updateSettingsTx(tx, id, p); err != nil {
				return err
			}
		}
		_, err := bumpSeq(tx, id)
		return err
	})
}

// newUserID allocates a user id above every id in use and every id ever
// deleted (kv users.high, kept by a trigger), so an id is never reused.
const newUserID = `(SELECT max(coalesce((SELECT max(id) FROM users), 0), coalesce((SELECT CAST(value AS INTEGER) FROM kv WHERE key = 'users.high'), 0)) + 1)`

func (s *Store) updateSettingsTx(tx *sql.Tx, id int64, p UserPatch) error {
	var curJSON, timesJSON string
	if err := tx.QueryRow(`SELECT settings, settings_times FROM users WHERE id = ?`, id).Scan(&curJSON, &timesJSON); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	now := s.now()
	times, err := decodeObject([]byte(timesJSON))
	if err != nil {
		times = map[string]any{}
	}
	var settings map[string]any
	if p.Settings != nil { // the whole object, stamped now
		if settings, err = decodeObject(*p.Settings); err != nil {
			return err
		}
		// Clients that send the whole object (native builds up to 326)
		// predate sound_processing and skip_silences, so whatever they
		// carry is an echo, possibly stale: keep the stored values and
		// stamps. Only settings_patch changes these two keys.
		cur, cerr := decodeObject([]byte(curJSON))
		if cerr != nil {
			cur = map[string]any{}
		}
		oldTimes := times
		times = map[string]any{}
		for _, k := range soundKeys {
			delete(settings, k)
		}
		leafTimes(times, settings, now, "")
		for _, k := range soundKeys {
			if v, ok := cur[k]; ok {
				settings[k] = v
			}
			if t, ok := oldTimes[k]; ok {
				times[k] = t
			}
		}
	} else {
		if settings, err = decodeObject([]byte(curJSON)); err != nil {
			settings = map[string]any{}
		}
	}
	if p.SettingsPatch != nil {
		patch, err := decodeObject(*p.SettingsPatch)
		if err != nil {
			return fmt.Errorf("settings_patch must be a JSON object")
		}
		if err := checkSoundKeys(patch); err != nil {
			return err
		}
		at := p.SettingsAt
		if at <= 0 || at > now+60_000 { // unset, or a clock running ahead
			at = now
		}
		mergeSettings(settings, times, patch, at, "")
	}
	b, _ := json.Marshal(settings)
	if len(b) > 64<<10 { // returned by every /api/me and sync
		return fmt.Errorf("settings must be under 64 KB")
	}
	t, _ := json.Marshal(times)
	_, err = tx.Exec(`UPDATE users SET settings = ?, settings_times = ? WHERE id = ?`, string(b), string(t), id)
	return err
}

// checkSoundKeys: sound_processing, skip_silences and listening_history are
// booleans the server reads (null in a patch removes the key: the server's
// default again). Only settings_patch changes them.
var soundKeys = []string{"sound_processing", "skip_silences", "listening_history"}

func checkSoundKeys(settings map[string]any) error {
	for _, k := range soundKeys {
		if v, ok := settings[k]; ok && v != nil {
			if _, isBool := v.(bool); !isBool {
				return fmt.Errorf("settings.%s must be true or false", k)
			}
		}
	}
	return nil
}

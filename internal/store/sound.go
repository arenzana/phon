// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Sound settings (sound redesign, migration 0027). sound_processing is the
// web's one switch: on plays the standard rendition, off the original.
// skip_silences is the shared Skip silences toggle, a playback behaviour of
// both clients. Each has a default in the person's settings and a nullable
// per-show value on the subscription (NULL = follow the default).
const (
	DefaultSoundProcessing = true
	DefaultSkipSilences    = false
)

// userBool reads a boolean key of users.settings as 1, 0 or NULL (absent,
// not a boolean, or settings that are not JSON).
func userBool(col, key string) string {
	return fmt.Sprintf(`(CASE WHEN json_valid(%[1]s) THEN CASE json_type(%[1]s, '$.%[2]s') WHEN 'true' THEN 1 WHEN 'false' THEN 0 END END)`, col, key)
}

// effectiveSound is the SQL for a person's effective value of a sound key
// on one subscription: the show's value, else their default, else the
// server's.
func effectiveSound(sub, userID, key string, def bool) string {
	return fmt.Sprintf(`coalesce(%s.%s, (SELECT %s FROM users WHERE id = %s), %d)`, sub, key, userBool("settings", key), userID, b2i(def))
}

// Sound is a person's effective sound settings for one episode.
type Sound struct {
	Processing bool
	// ProcessingFrom says which layer decided Processing: "show" (the
	// subscription's value), "user" (their default) or "default".
	ProcessingFrom string
	SkipSilences   bool
}

// SoundFor resolves a person's sound settings for an episode: the show's
// values (when they follow it and set them), else their defaults, else the
// server's. ErrNotFound when the user or the episode does not exist.
func (s *Store) SoundFor(userID, episodeID int64) (Sound, error) {
	var userProc, userSkip, showProc, showSkip sql.NullBool
	err := s.db.QueryRow(`SELECT `+userBool("u.settings", "sound_processing")+`, `+userBool("u.settings", "skip_silences")+`,
		sub.sound_processing, sub.skip_silences
		FROM users u JOIN episodes e ON e.id = ?
		LEFT JOIN subscriptions sub ON sub.user_id = u.id AND sub.show_id = e.show_id
		WHERE u.id = ?`, episodeID, userID).Scan(&userProc, &userSkip, &showProc, &showSkip)
	if errors.Is(err, sql.ErrNoRows) {
		return Sound{}, ErrNotFound
	}
	if err != nil {
		return Sound{}, err
	}
	snd := Sound{Processing: DefaultSoundProcessing, ProcessingFrom: "default", SkipSilences: DefaultSkipSilences}
	switch {
	case showProc.Valid:
		snd.Processing, snd.ProcessingFrom = showProc.Bool, "show"
	case userProc.Valid:
		snd.Processing, snd.ProcessingFrom = userProc.Bool, "user"
	}
	switch {
	case showSkip.Valid:
		snd.SkipSilences = showSkip.Bool
	case userSkip.Valid:
		snd.SkipSilences = userSkip.Bool
	}
	return snd, nil
}

// WantingStandard lists who has an episode in their Inbox or Queue, or
// prepared ahead, and has sound processing effectively on for its show:
// the people the standard rendition is made for (the caller also checks
// that they use the web, WantsRenders).
func (s *Store) WantingStandard(episodeID int64) []int64 {
	rows, err := s.db.Query(`SELECT ue.user_id FROM user_episodes ue
		JOIN episodes e ON e.id = ue.episode_id
		LEFT JOIN subscriptions sub ON sub.user_id = ue.user_id AND sub.show_id = e.show_id
		WHERE ue.episode_id = ? AND (ue.state IN ('inbox', 'queued') OR ue.prepared > 0)
		AND `+effectiveSound("sub", "ue.user_id", "sound_processing", DefaultSoundProcessing)+` = 1
		ORDER BY ue.user_id`, episodeID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var u int64
		if rows.Scan(&u) == nil {
			out = append(out, u)
		}
	}
	return out
}

// KeepRecentRendition is how long a rendition someone played stays after it
// stopped being current: a player may still be on it until it switches.
const KeepRecentRendition = 24 * time.Hour

// LegacyRendition is a rendition the legacy clean-up removes (or, in
// dry-run, would remove).
type LegacyRendition struct {
	ID         int64  `json:"id"`
	EpisodeID  int64  `json:"episode_id"`
	Episode    string `json:"episode"`
	Show       string `json:"show"`
	Key        string `json:"key"`
	Status     string `json:"status"`
	Bytes      int64  `json:"bytes"`
	LastUsedAt int64  `json:"last_used_at"`
	Path       string `json:"-"`
}

// LegacyRenditions lists the renditions whose key is not current (the
// standard rendition's), oldest use first, except those kept:
//   - pending or running;
//   - used since usedSince (a player may be on it until it switches);
//   - the only processed copy of an episode whose current rendition is not
//     ready: of an episode's ready final renditions, the most recently used
//     one is kept until the current one exists.
func (s *Store) LegacyRenditions(current string, usedSince time.Time, limit int) ([]LegacyRendition, error) {
	rows, err := s.db.Query(`SELECT r.id, r.episode_id, e.title, sh.title, r.key, r.status, r.bytes, r.last_used_at, r.path
		FROM renditions r JOIN episodes e ON e.id = r.episode_id JOIN shows sh ON sh.id = e.show_id
		WHERE r.key != ?1
		AND r.status NOT IN ('pending', 'running')
		AND r.last_used_at < ?2
		AND NOT (r.stage = 'final' AND r.status = 'ready'
			AND NOT EXISTS (SELECT 1 FROM renditions c WHERE c.episode_id = r.episode_id AND c.stage = 'final' AND c.key = ?1 AND c.status = 'ready')
			AND NOT EXISTS (SELECT 1 FROM renditions o WHERE o.episode_id = r.episode_id AND o.id != r.id
				AND o.stage = 'final' AND o.status = 'ready' AND o.key != ?1
				AND (o.last_used_at > r.last_used_at OR (o.last_used_at = r.last_used_at AND o.id > r.id))))
		ORDER BY r.last_used_at, r.id LIMIT ?3`, current, usedSince.UnixMilli(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LegacyRendition{}
	for rows.Next() {
		var l LegacyRendition
		if err := rows.Scan(&l.ID, &l.EpisodeID, &l.Episode, &l.Show, &l.Key, &l.Status, &l.Bytes, &l.LastUsedAt, &l.Path); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

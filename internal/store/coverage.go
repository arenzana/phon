// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
)

// AIFlags says who the server's AI key pays for and whose own-key results
// are shared (design notes "Who pays for AI").
type AIFlags struct {
	Covered bool `json:"covered"` // the server's key pays for their shows (admins always)
	Trusted bool `json:"trusted"` // results from their own key are shared with everyone
}

// UserAIFlags returns a user's flags; an admin is always covered.
func (s *Store) UserAIFlags(userID int64) AIFlags {
	var admin, covered, trusted bool
	s.db.QueryRow(`SELECT is_admin, ai_covered, ai_trusted FROM users WHERE id = ?`, userID).Scan(&admin, &covered, &trusted)
	return AIFlags{Covered: admin || covered, Trusted: admin || covered || trusted}
}

// SetUserAIFlags sets a user's flags.
func (s *Store) SetUserAIFlags(userID int64, f AIFlags) error {
	res, err := s.db.Exec(`UPDATE users SET ai_covered = ?, ai_trusted = ? WHERE id = ?`, f.Covered, f.Trusted, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// EpisodeCovered reports whether a covered user (or an admin) follows the
// episode's show: only then does the server's AI key pay for it.
func (s *Store) EpisodeCovered(episodeID int64) bool {
	var n int
	s.db.QueryRow(`SELECT count(*) FROM episodes e JOIN subscriptions sub ON sub.show_id = e.show_id
		JOIN users u ON u.id = sub.user_id WHERE e.id = ? AND (u.is_admin = 1 OR u.ai_covered = 1)`, episodeID).Scan(&n)
	return n > 0
}

// ReplaceUserChapters replaces one user's own chapters of a source (made
// with their own key, not shared).
func (s *Store) ReplaceUserChapters(ownerID, episodeID int64, source string, chapters []NewChapter) error {
	if err := s.replaceChaptersOwner(ownerID, episodeID, source, chapters); err != nil {
		return err
	}
	s.episodeEvent(episodeID, chapterWhat(source))
	return nil
}

// HasUserChapters reports whether a user has their own chapters of a source.
func (s *Store) HasUserChapters(ownerID, episodeID int64, source string) bool {
	var n int
	s.db.QueryRow(`SELECT count(*) FROM chapters WHERE episode_id = ? AND source = ? AND owner_id = ?`, episodeID, source, ownerID).Scan(&n)
	return n > 0
}

// VisibleChapterCount counts the table-of-contents chapters (not ads or
// sponsor reads) a user sees on an episode: shared ones and their own.
func (s *Store) VisibleChapterCount(userID, episodeID int64) int {
	var n int
	s.db.QueryRow(`SELECT count(*) FROM chapters WHERE episode_id = ? AND source IN ('feed', 'id3', 'notes', 'generated')
		AND owner_id IN (0, ?)`, episodeID, userID).Scan(&n)
	return n
}

// PutUserAutoSpeakers stores speaker names from a user's own key, for that
// user only. Names already there stay.
func (s *Store) PutUserAutoSpeakers(userID, episodeID int64, names map[string]SpeakerName) error {
	have := s.userAutoSpeakers(userID, episodeID)
	for id, n := range names {
		if have[id].Name == "" && n.Name != "" {
			have[id] = n
		}
	}
	b, _ := json.Marshal(have)
	_, err := s.db.Exec(`INSERT INTO user_auto_speakers (user_id, episode_id, speakers) VALUES (?, ?, ?)
		ON CONFLICT (user_id, episode_id) DO UPDATE SET speakers = excluded.speakers`, userID, episodeID, string(b))
	if err == nil {
		s.episodeEvent(episodeID, "speakers")
	}
	return err
}

func (s *Store) userAutoSpeakers(userID, episodeID int64) map[string]SpeakerName {
	var raw string
	err := s.db.QueryRow(`SELECT speakers FROM user_auto_speakers WHERE user_id = ? AND episode_id = ?`, userID, episodeID).Scan(&raw)
	out := map[string]SpeakerName{}
	if err != nil && err != sql.ErrNoRows {
		return out
	}
	json.Unmarshal([]byte(raw), &out)
	return out
}

// DeviceAIResult is one upload, for the record.
type DeviceAIResult struct {
	UserID, EpisodeID int64
	Role              string
	SpecVersion       int
	Model             string
	In, Out           int64
	Shared            bool
	Summary           string
}

// RecordDeviceAIResult logs an upload.
func (s *Store) RecordDeviceAIResult(r DeviceAIResult) {
	s.db.Exec(`INSERT INTO ai_device_results (at, user_id, episode_id, role, spec_version, model, tokens_in, tokens_out, shared, summary)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, s.now(), r.UserID, r.EpisodeID, r.Role, r.SpecVersion, r.Model, r.In, r.Out, r.Shared, r.Summary)
}

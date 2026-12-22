// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Asset is the one downloaded copy of an episode's audio.
type Asset struct {
	EpisodeID   int64
	Path        string
	Bytes       int64
	SHA256      string
	ContentType string
	Duration    float64
	// Token names this copy in its ETag ("o-<episode>-<token>"). A fill picks it
	// before the first byte, so a download streamed from the growing copy and
	// the finished file share one ETag. Copies from before 0.1.5 have none:
	// their ETag uses the content hash.
	Token string
}

func (s *Store) Asset(episodeID int64) (Asset, error) {
	a := Asset{EpisodeID: episodeID}
	err := s.db.QueryRow(`SELECT path, bytes, sha256, content_type, duration, token FROM assets WHERE episode_id = ?`, episodeID).
		Scan(&a.Path, &a.Bytes, &a.SHA256, &a.ContentType, &a.Duration, &a.Token)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// PutAsset is putAssetTx plus an episode event for open players.
func (s *Store) PutAsset(a Asset) error {
	if err := s.putAssetTx(a); err != nil {
		return err
	}
	s.episodeEvent(a.EpisodeID, "download")
	return nil
}

func (s *Store) putAssetTx(a Asset) error {
	now := s.now()
	_, err := s.db.Exec(`INSERT INTO assets (episode_id, path, bytes, sha256, content_type, duration, token, fetched_at, last_used_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(episode_id) DO UPDATE SET path = excluded.path, bytes = excluded.bytes,
		sha256 = excluded.sha256, content_type = excluded.content_type, duration = excluded.duration, token = excluded.token,
		fetched_at = excluded.fetched_at, last_used_at = excluded.last_used_at`, a.EpisodeID, a.Path, a.Bytes, a.SHA256, a.ContentType, a.Duration, a.Token, now, now)
	if err == nil && a.Duration > 0 {
		// Feeds often omit or misstate the length; the file knows.
		_, err = s.db.Exec(`UPDATE episodes SET duration = ? WHERE id = ? AND abs(duration - ?) > 2`, a.Duration, a.EpisodeID, a.Duration)
	}
	return err
}

// Rendition is processed audio ready to play.
type Rendition struct {
	EpisodeID   int64           `json:"-"`
	Key         string          `json:"key"`
	Path        string          `json:"-"`
	Bytes       int64           `json:"bytes"`
	ContentType string          `json:"content_type"`
	Duration    float64         `json:"duration"`
	Timeline    json.RawMessage `json:"timeline,omitempty"` // kept source ranges; absent = same timeline as the source
	Settings    json.RawMessage `json:"settings"`
	Loudness    json.RawMessage `json:"loudness,omitempty"`
}

// Rendition returns the ready final rendition for a settings key and marks it used.
func (s *Store) Rendition(episodeID int64, key string) (Rendition, error) {
	r := Rendition{EpisodeID: episodeID, Key: key}
	var timeline, settings, loudness string
	err := s.db.QueryRow(`SELECT path, bytes, content_type, duration, timeline, settings, loudness FROM renditions
		WHERE episode_id = ? AND stage = 'final' AND key = ? AND status = 'ready'`, episodeID, key).
		Scan(&r.Path, &r.Bytes, &r.ContentType, &r.Duration, &timeline, &settings, &loudness)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if timeline != "" {
		r.Timeline = json.RawMessage(timeline)
	}
	if loudness != "" {
		r.Loudness = json.RawMessage(loudness)
	}
	r.Settings = json.RawMessage(settings)
	now := s.now()
	s.db.Exec(`UPDATE renditions SET last_used_at = ? WHERE episode_id = ? AND stage = 'final' AND key = ?`, now, episodeID, key)
	s.db.Exec(`UPDATE assets SET last_used_at = ? WHERE episode_id = ?`, now, episodeID)
	return r, nil
}

func (s *Store) PutRendition(r Rendition) error {
	now := s.now()
	_, err := s.db.Exec(`INSERT INTO renditions (episode_id, stage, key, settings, status, path, bytes, content_type, duration, timeline, loudness, created_at, last_used_at)
		VALUES (?, 'final', ?, ?, 'ready', ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(episode_id, stage, key) DO UPDATE SET settings = excluded.settings, status = 'ready', path = excluded.path, bytes = excluded.bytes,
		content_type = excluded.content_type, duration = excluded.duration, timeline = excluded.timeline, loudness = excluded.loudness,
		error = '', last_used_at = excluded.last_used_at`,
		r.EpisodeID, r.Key, string(r.Settings), r.Path, r.Bytes, r.ContentType, r.Duration, string(r.Timeline), string(r.Loudness), now, now)
	return err
}

// AudioBytes is all audio on disk: downloads and renditions.
func (s *Store) AudioBytes() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT (SELECT coalesce(sum(bytes), 0) FROM assets) + (SELECT coalesce(sum(bytes), 0) FROM renditions WHERE status = 'ready')`).Scan(&n)
	return n, err
}

// UserAudioBytes is the audio held for a user: everything stored for the
// episodes in their Queue.
func (s *Store) UserAudioBytes(userID int64) (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT coalesce(sum(
			coalesce((SELECT bytes FROM assets WHERE episode_id = ue.episode_id), 0) +
			coalesce((SELECT sum(bytes) FROM renditions WHERE episode_id = ue.episode_id AND status = 'ready'), 0)), 0)
		FROM user_episodes ue WHERE ue.user_id = ? AND ue.state = 'queued'`, userID).Scan(&n)
	return n, err
}

// StoredAudio is an episode's files, for pruning.
type StoredAudio struct {
	EpisodeID int64
	Paths     []string
	Bytes     int64
}

// PruneCandidates lists stored audio in the order it should go when the
// server is over its cap: episodes in nobody's Queue first (played and
// dismissed ones), least recently used first. Queued episodes are never listed.
func (s *Store) PruneCandidates(limit int) ([]StoredAudio, error) {
	rows, err := s.db.Query(`SELECT a.episode_id FROM assets a
		WHERE NOT EXISTS (SELECT 1 FROM user_episodes ue WHERE ue.episode_id = a.episode_id AND ue.state = 'queued')
		ORDER BY a.last_used_at LIMIT ?`, limit)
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
	out := []StoredAudio{}
	for _, id := range ids {
		sa := StoredAudio{EpisodeID: id}
		rs, err := s.db.Query(`SELECT path, bytes FROM assets WHERE episode_id = ? UNION ALL SELECT path, bytes FROM renditions WHERE episode_id = ? AND path != ''`, id, id)
		if err != nil {
			return nil, err
		}
		for rs.Next() {
			var p string
			var b int64
			if err := rs.Scan(&p, &b); err != nil {
				rs.Close()
				return nil, err
			}
			sa.Paths = append(sa.Paths, p)
			sa.Bytes += b
		}
		rs.Close()
		out = append(out, sa)
	}
	return out, nil
}

// ForgetAudio removes the records of an episode's stored audio (the caller
// deletes the files).
func (s *Store) ForgetAudio(episodeID int64) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM renditions WHERE episode_id = ?`, episodeID); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM assets WHERE episode_id = ?`, episodeID)
		return err
	})
}

// AudioSettings returns the user's audio settings JSON for an episode: the
// subscription's override and the user's default (” when unset).
func (s *Store) AudioSettings(userID, episodeID int64) (userDefault, showOverride string, err error) {
	var settings string
	var audio sql.NullString
	err = s.db.QueryRow(`SELECT u.settings, sub.audio FROM users u
		JOIN episodes e ON e.id = ?
		LEFT JOIN subscriptions sub ON sub.user_id = u.id AND sub.show_id = e.show_id
		WHERE u.id = ?`, episodeID, userID).Scan(&settings, &audio)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	var obj struct {
		Audio json.RawMessage `json:"audio"`
	}
	json.Unmarshal([]byte(settings), &obj)
	if len(obj.Audio) > 0 && string(obj.Audio) != "null" {
		userDefault = string(obj.Audio)
	}
	if audio.Valid && audio.String != "null" {
		showOverride = audio.String
	}
	return userDefault, showOverride, nil
}

// EpisodeArt returns an episode's own artwork URL and its show's.
func (s *Store) EpisodeArt(episodeID int64) (episodeImage, showImage string, err error) {
	err = s.db.QueryRow(`SELECT e.image_url, s.image_url FROM episodes e JOIN shows s ON s.id = e.show_id WHERE e.id = ?`, episodeID).Scan(&episodeImage, &showImage)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return
}

// ShowImage returns a show's artwork URL.
func (s *Store) ShowImage(showID int64) (string, error) {
	var u string
	err := s.db.QueryRow(`SELECT image_url FROM shows WHERE id = ?`, showID).Scan(&u)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return u, err
}

// AssetEpisodes lists the episodes that have a stored original.
func (s *Store) AssetEpisodes() ([]int64, error) {
	rows, err := s.db.Query(`SELECT episode_id FROM assets ORDER BY episode_id`)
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

// UnusedAudio returns stored audio (assets and renditions) no user has a use
// for any more, and has not for a while: last touched before cut, and
//   - in nobody's Inbox, Queue or snoozed list,
//   - not in progress for anyone (a position, not played or dismissed),
//   - no user's state, position or play changed since cut,
//   - no unfinished job, open device job or pending rendition needs it.
//
// Unsubscribing dismisses the show's Inbox items, so shows nobody follows
// fall out too. Transcripts, chapters, speakers and metadata stay.
func (s *Store) UnusedAudio(cut time.Time, limit int) ([]StoredAudio, error) {
	c := cut.UnixMilli()
	rows, err := s.db.Query(`SELECT f.episode_id FROM (
			SELECT episode_id, last_used_at FROM assets
			UNION ALL SELECT episode_id, last_used_at FROM renditions WHERE path != ''
		) f
		GROUP BY f.episode_id HAVING max(f.last_used_at) < ?1
		AND NOT EXISTS (SELECT 1 FROM user_episodes ue WHERE ue.episode_id = f.episode_id AND (
			ue.state IN ('inbox', 'queued', 'snoozed')
			OR (ue.position > 0 AND ue.state NOT IN ('played', 'dismissed'))
			OR max(ue.state_at, ue.position_at, ue.played_at) >= ?1))
		AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.status IN ('queued', 'running')
			AND json_extract(j.payload, '$.episode') = f.episode_id)
		AND NOT EXISTS (SELECT 1 FROM edge_jobs ej WHERE ej.episode_id = f.episode_id AND ej.status = 'open')
		AND NOT EXISTS (SELECT 1 FROM renditions r WHERE r.episode_id = f.episode_id AND r.status IN ('pending', 'running'))
		ORDER BY max(f.last_used_at) LIMIT ?2`, c, limit)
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
	out := []StoredAudio{}
	for _, id := range ids {
		sa := StoredAudio{EpisodeID: id}
		rs, err := s.db.Query(`SELECT path, bytes FROM assets WHERE episode_id = ? UNION ALL SELECT path, bytes FROM renditions WHERE episode_id = ? AND path != ''`, id, id)
		if err != nil {
			return nil, err
		}
		for rs.Next() {
			var p string
			var b int64
			if err := rs.Scan(&p, &b); err != nil {
				rs.Close()
				return nil, err
			}
			sa.Paths = append(sa.Paths, p)
			sa.Bytes += b
		}
		rs.Close()
		out = append(out, sa)
	}
	return out, nil
}

// AudioFreed adds to the running total of audio removed because nobody
// needed it (shown in /admin).
func (s *Store) AudioFreed(episodes int, bytes int64) error {
	_, err := s.db.Exec(`INSERT INTO kv (key, value) VALUES ('audio:freed', ?)
		ON CONFLICT(key) DO UPDATE SET value = json_object(
			'episodes', coalesce(json_extract(kv.value, '$.episodes'), 0) + ?,
			'bytes', coalesce(json_extract(kv.value, '$.bytes'), 0) + ?)`,
		fmt.Sprintf(`{"episodes":%d,"bytes":%d}`, episodes, bytes), episodes, bytes)
	return err
}

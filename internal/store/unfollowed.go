// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"time"
)

// KeepUnfollowedAudio is how long a show's media files stay after its last
// subscriber leaves, so an accidental unsubscribe doesn't mean fetching and
// rendering everything again.
const KeepUnfollowedAudio = 7 * 24 * time.Hour

// KeepPositionAudio is how long a saved listening position protects the files
// of an episode of a show nobody follows: from when it was last played or the
// position last changed. After that the files may go (the rows stay, so the
// position does too, and the audio is fetched again if someone plays it).
const KeepPositionAudio = 30 * 24 * time.Hour

// MarkUnfollowed records when shows lost their last subscriber, and forgets
// it for shows followed again. Run by housekeeping before UnfollowedAudio.
func (s *Store) MarkUnfollowed() error {
	now := s.now()
	if _, err := s.db.Exec(`UPDATE shows SET unfollowed_at = ? WHERE unfollowed_at = 0
		AND NOT EXISTS (SELECT 1 FROM subscriptions sub WHERE sub.show_id = shows.id)`, now); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE shows SET unfollowed_at = 0 WHERE unfollowed_at > 0
		AND EXISTS (SELECT 1 FROM subscriptions sub WHERE sub.show_id = shows.id)`)
	return err
}

// audioKept is the SQL condition (on f.episode_id, with ?1 the cut-off in
// Unix ms) under which an episode's files are never removed by the clean-ups:
//   - in someone's Inbox, Queue or snoozed list, or with a listening position
//     (for the unneeded clean-up only while unfinished: positionClause);
//   - someone's state, position or play changed since the cut-off;
//   - a bookmark or a shared clip or link points into it;
//   - the App Review demo account has it (its shows are reset nightly);
//   - an unfinished job, open device job or pending rendition needs it.
func audioKept(positionClause string) string {
	return `(EXISTS (SELECT 1 FROM user_episodes ue WHERE ue.episode_id = f.episode_id AND (
			ue.state IN ('inbox', 'queued', 'snoozed')
			OR ` + positionClause + `
			OR max(ue.state_at, ue.position_at, ue.played_at) >= ?1
			OR ue.user_id = (SELECT CAST(value AS INTEGER) FROM kv WHERE key = '` + demoUserKey + `')))
		OR EXISTS (SELECT 1 FROM bookmarks b WHERE b.episode_id = f.episode_id AND b.deleted = 0)
		OR EXISTS (SELECT 1 FROM shares sh WHERE sh.episode_id = f.episode_id)
		OR EXISTS (SELECT 1 FROM jobs j WHERE j.status IN ('queued', 'running') AND json_extract(j.payload, '$.episode') = f.episode_id)
		OR EXISTS (SELECT 1 FROM edge_jobs ej WHERE ej.episode_id = f.episode_id AND ej.status = 'open')
		OR EXISTS (SELECT 1 FROM renditions r WHERE r.episode_id = f.episode_id AND r.status IN ('pending', 'running')))`
}

// UnfollowedAudio returns the stored audio (original copies and renditions)
// of shows nobody has followed since before cut, whose files nobody used
// since then either, other than episodes someone still has a use for
// (audioKept: here a listening position counts, finished or not, for
// KeepPositionAudio after it was last played or changed). The
// show, its episodes, transcripts, chapters and analysis stay: only the files
// go, and their rows, so they are fetched again if someone follows the show
// and plays an episode.
func (s *Store) UnfollowedAudio(cut time.Time, limit int) ([]StoredAudio, error) {
	rows, err := s.db.Query(`SELECT f.episode_id FROM (
			SELECT episode_id, last_used_at FROM assets
			UNION ALL SELECT episode_id, last_used_at FROM renditions WHERE path != ''
		) f JOIN episodes e ON e.id = f.episode_id JOIN shows sh ON sh.id = e.show_id
		WHERE sh.unfollowed_at > 0 AND sh.unfollowed_at < ?1
		AND NOT EXISTS (SELECT 1 FROM subscriptions sub WHERE sub.show_id = sh.id)
		GROUP BY f.episode_id HAVING max(f.last_used_at) < ?1
		AND NOT `+audioKept(`(ue.position > 0 AND max(ue.position_at, ue.played_at) >= ?3)`)+`
		ORDER BY max(f.last_used_at) LIMIT ?2`, cut.UnixMilli(), limit, s.Now().Add(-KeepPositionAudio).UnixMilli())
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
	return s.storedAudio(ids)
}

// UnfollowedShow is one show in the clean-up's plan (admin, dry run).
type UnfollowedShow struct {
	ShowID       int64  `json:"show_id"`
	Title        string `json:"title"`
	UnfollowedAt int64  `json:"unfollowed_at"`
	Episodes     int    `json:"episodes"`
	Bytes        int64  `json:"bytes"`
}

// UnfollowedPlan groups what UnfollowedAudio would remove by show.
func (s *Store) UnfollowedPlan(cut time.Time) ([]UnfollowedShow, error) {
	audio, err := s.UnfollowedAudio(cut, 100000)
	if err != nil {
		return nil, err
	}
	by := map[int64]*UnfollowedShow{}
	var order []int64
	for _, a := range audio {
		var u UnfollowedShow
		if err := s.db.QueryRow(`SELECT sh.id, sh.title, sh.unfollowed_at FROM episodes e JOIN shows sh ON sh.id = e.show_id WHERE e.id = ?`, a.EpisodeID).
			Scan(&u.ShowID, &u.Title, &u.UnfollowedAt); err != nil {
			return nil, err
		}
		p := by[u.ShowID]
		if p == nil {
			p = &u
			by[u.ShowID] = p
			order = append(order, u.ShowID)
		}
		p.Episodes++
		p.Bytes += a.Bytes
	}
	out := make([]UnfollowedShow, 0, len(order))
	for _, id := range order {
		out = append(out, *by[id])
	}
	return out, nil
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"errors"
)

// Per-user transcripts: made on the device of a user who is not the admin,
// covered or trusted, so they apply to that user only (docs/api.md, "Edge
// transcription"). Shared readers (Transcript, word spans, profanity, the
// AI jobs) never see them; TranscriptFor gives one to its owner when no
// shared transcript does.

// PutUserTranscript stores one user's own transcript of an episode,
// replacing their previous one. segmentsJSON must be a JSON array of
// segments.
func (s *Store) PutUserTranscript(userID, episodeID int64, engine, language string, segmentsJSON []byte) error {
	timed, err := segmentsTimed(segmentsJSON)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO user_transcripts (user_id, episode_id, engine, language, timed, segments, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, episode_id) DO UPDATE SET engine = excluded.engine, language = excluded.language,
			timed = excluded.timed, segments = excluded.segments, created_at = excluded.created_at`,
		userID, episodeID, engine, language, b2i(timed), string(segmentsJSON), s.now())
	return err
}

// UserTranscript returns one user's own transcript of an episode (source
// "stt", Private set). ErrNotFound when there is none.
func (s *Store) UserTranscript(userID, episodeID int64) (Transcript, error) {
	t := Transcript{EpisodeID: episodeID, Source: TranscriptSTT, Private: true}
	var segs string
	err := s.db.QueryRow(`SELECT engine, language, timed, segments, created_at FROM user_transcripts
		WHERE user_id = ? AND episode_id = ?`, userID, episodeID).
		Scan(&t.Engine, &t.Language, &t.Timed, &segs, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	t.Segments = []byte(segs)
	return t, err
}

// TranscriptFor is Transcript for what a user is shown: the shared
// transcript wins; the user's own is the fallback when there is no timed
// shared one (source "" or "stt"). It does not check that the user may see
// the episode.
func (s *Store) TranscriptFor(userID, episodeID int64, source string) (Transcript, error) {
	t, err := s.Transcript(episodeID, source)
	if (err == nil && (t.Timed || source == TranscriptFeed)) || source == TranscriptFeed || (err != nil && !errors.Is(err, ErrNotFound)) {
		return t, err
	}
	if own, oerr := s.UserTranscript(userID, episodeID); oerr == nil {
		return own, nil
	}
	return t, err
}

// dropUserTranscripts removes an episode's per-user transcripts once a
// timed shared one is in: it wins for everyone, so they would never show.
func (s *Store) dropUserTranscripts(episodeID int64) {
	s.db.Exec(`DELETE FROM user_transcripts WHERE episode_id = ?`, episodeID)
}

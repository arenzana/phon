// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"phon/internal/feed"
	"strings"

	"phon/internal/wordspans"
)

// Transcript sources.
const (
	TranscriptFeed = "feed" // the publisher's podcast:transcript
	TranscriptSTT  = "stt"  // our own speech-to-text
)

// Transcript is one stored transcript of an episode.
type Transcript struct {
	EpisodeID int64  `json:"-"`
	Source    string `json:"source"` // feed | stt
	Engine    string `json:"engine"` // feed: the file format (vtt, srt, json, html, text); stt: the model
	Language  string `json:"language"`
	// Timed is true when at least one segment carries a time, so the
	// transcript can drive seeking. An untimed one is text only.
	Timed     bool            `json:"timed"`
	Segments  json.RawMessage `json:"segments"` // [{start, end, speaker, text}]
	CreatedAt int64           `json:"created_at"`
	// Fixes are the name corrections applied to our own transcript.
	Fixes []TranscriptFix `json:"fixes,omitempty"`
	// Private is true for a transcript made on the user's own device that
	// applies to them only (see PutUserTranscript).
	Private bool `json:"private,omitempty"`
}

// TranscriptFix is a misheard name corrected to the feed's spelling.
type TranscriptFix struct {
	Heard   string `json:"heard"`
	Correct string `json:"correct"`
	Count   int    `json:"count"`
}

// segmentsTimed reports whether any segment has end > start or start > 0.
func segmentsTimed(segmentsJSON []byte) (bool, error) {
	var segs []struct {
		Start float64 `json:"start"`
		End   float64 `json:"end"`
	}
	if err := json.Unmarshal(segmentsJSON, &segs); err != nil {
		return false, fmt.Errorf("store: transcript segments: %w", err)
	}
	for _, g := range segs {
		if g.End > g.Start || g.Start > 0 {
			return true, nil
		}
	}
	return false, nil
}

// PutTranscript stores an episode's transcript from one source ("feed" or
// "stt"), replacing the previous one from that source. segmentsJSON must be a
// JSON array of segments.
func (s *Store) PutTranscript(episodeID int64, source, engine, language string, segmentsJSON []byte) error {
	if source != TranscriptFeed && source != TranscriptSTT {
		return fmt.Errorf("store: unknown transcript source %q", source)
	}
	timed, err := segmentsTimed(segmentsJSON)
	if err != nil {
		return err
	}
	// The same publisher file again (a labelled one keeps the file as it came
	// in original_segments): its speaker labels stay.
	same := false
	if source == TranscriptFeed {
		s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM transcripts WHERE episode_id = ? AND source = ? AND (segments = ? OR original_segments = ?))`,
			episodeID, TranscriptFeed, string(segmentsJSON), string(segmentsJSON)).Scan(&same)
	}
	if source == TranscriptSTT || (timed && !same) {
		// Other segments: other speakers, so other voice summaries. A timed
		// publisher transcript is the one labelled from now on (SpeakerSource).
		s.db.Exec(`DELETE FROM episode_voices WHERE episode_id = ? AND NOT EXISTS (
			SELECT 1 FROM transcripts WHERE episode_id = ? AND source = ? AND segments = ?)`, episodeID, episodeID, source, string(segmentsJSON))
	}
	_, err = s.db.Exec(`INSERT INTO transcripts (episode_id, source, engine, language, timed, segments, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(episode_id, source) DO UPDATE SET engine = excluded.engine, language = excluded.language,
			timed = excluded.timed, created_at = excluded.created_at, fixes = '[]',
			segments = CASE WHEN ? THEN transcripts.segments ELSE excluded.segments END,
			original_segments = CASE WHEN ? THEN transcripts.original_segments ELSE '' END,
			speakers = CASE WHEN ? OR transcripts.segments = excluded.segments THEN transcripts.speakers ELSE '{}' END`,
		episodeID, source, engine, language, b2i(timed), string(segmentsJSON), s.now(), same, same, same)
	if err != nil {
		return err
	}
	if timed {
		s.dropUserTranscripts(episodeID)
	}
	if source == TranscriptSTT || (timed && !same) {
		s.SetNoSpeakersReason(episodeID, "") // a new transcript: the speakers job runs again
	}
	s.RefreshProfanity(episodeID)
	s.episodeEvent(episodeID, "transcript")
	if len(wordspans.Words(segmentsJSON)) > 0 {
		s.episodeEvent(episodeID, "word_spans")
	}
	if s.TranscriptSaved != nil {
		s.TranscriptSaved(episodeID)
	}
	return nil
}

// WantingRender lists who should have an episode rendered ahead: users
// with it queued or prepared for them.
func (s *Store) WantingRender(episodeID int64) []int64 {
	rows, err := s.db.Query(`SELECT user_id FROM user_episodes WHERE episode_id = ? AND (state = 'queued' OR prepared > 0)`, episodeID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var u int64
		rows.Scan(&u)
		out = append(out, u)
	}
	return out
}

// TranscriptStamp changes whenever an episode's transcripts do: the
// newest created_at (fixes keep it, so a name fix does not count), 0 when
// there is none.
func (s *Store) TranscriptStamp(episodeID int64) int64 {
	var at int64
	s.db.QueryRow(`SELECT coalesce(max(created_at), 0) FROM transcripts WHERE episode_id = ?`, episodeID).Scan(&at)
	return at
}

// RefreshProfanity counts the swear words in an episode's best transcript
// and, when the count changed, bumps the sync sequence of everyone who has
// the episode, so their lists show it.
func (s *Store) RefreshProfanity(episodeID int64) {
	t, err := s.Transcript(episodeID, "")
	if err != nil {
		return
	}
	var segs []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(t.Segments, &segs) != nil {
		return
	}
	var b strings.Builder
	for _, sg := range segs {
		b.WriteString(sg.Text)
		b.WriteByte(' ')
	}
	n := wordspans.CountProfanity(b.String(), t.Language)
	var users []int64
	err = s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE episodes SET profanity_count = ? WHERE id = ? AND profanity_count IS NOT ?`, n, episodeID, n)
		if err != nil {
			return err
		}
		if k, _ := res.RowsAffected(); k == 0 {
			return nil
		}
		rows, err := tx.Query(`SELECT user_id FROM user_episodes WHERE episode_id = ?`, episodeID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var u int64
			rows.Scan(&u)
			users = append(users, u)
		}
		rows.Close()
		for _, u := range users {
			seq, err := bumpSeq(tx, u)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE user_episodes SET seq = ? WHERE user_id = ? AND episode_id = ?`, seq, u, episodeID); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && len(users) > 0 {
		if s.EpisodeChanged != nil {
			s.EpisodeChanged(users...)
		}
		s.episodeEvent(episodeID, "profanity")
	}
}

// Transcript returns an episode's transcript from a source. With source ""
// the publisher's is preferred and our own is the fallback. It does not check
// who is asking. ErrNotFound when there is none.
func (s *Store) Transcript(episodeID int64, source string) (Transcript, error) {
	t := Transcript{EpisodeID: episodeID}
	var segs, fixes string
	err := s.db.QueryRow(`SELECT source, engine, language, timed, segments, created_at, fixes FROM transcripts
		WHERE episode_id = ? AND (? = '' OR source = ?)
		ORDER BY timed DESC, CASE source WHEN 'feed' THEN 0 ELSE 1 END LIMIT 1`, episodeID, source, source).
		Scan(&t.Source, &t.Engine, &t.Language, &t.Timed, &segs, &t.CreatedAt, &fixes)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	json.Unmarshal([]byte(fixes), &t.Fixes)
	t.Segments = json.RawMessage(segs)
	if err == nil && t.Source == "feed" && t.Timed {
		t.Segments = s.shiftSegments(episodeID, t.Segments)
	}
	if err == nil && t.Source == "feed" && !t.Timed {
		t.Segments = feed.SplitUntimed(t.Segments) // stored before plain text was split into paragraphs
	}
	return t, err
}

// SpeakerSource is the transcript speaker labels go on: the publisher's when
// it is timed (diarized onto its segments, its text untouched), else our own.
func (s *Store) SpeakerSource(episodeID int64) string {
	var feedTimed bool
	s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM transcripts WHERE episode_id = ? AND source = ? AND timed = 1)`, episodeID, TranscriptFeed).Scan(&feedTimed)
	if feedTimed {
		return TranscriptFeed
	}
	return TranscriptSTT
}

// speakerSourceSQL is true for the transcript row t that speaker labels go
// on (SpeakerSource).
const speakerSourceSQL = `t.timed = 1 AND (t.source = 'feed' OR NOT EXISTS (
	SELECT 1 FROM transcripts f WHERE f.episode_id = t.episode_id AND f.source = 'feed' AND f.timed = 1))`

// RawTranscript is Transcript from one source as stored: a publisher's
// times are not moved onto Phon's copy (FeedShift does that).
func (s *Store) RawTranscript(episodeID int64, source string) (Transcript, error) {
	t := Transcript{EpisodeID: episodeID, Source: source}
	var segs string
	err := s.db.QueryRow(`SELECT engine, language, timed, segments, created_at FROM transcripts WHERE episode_id = ? AND source = ?`,
		episodeID, source).Scan(&t.Engine, &t.Language, &t.Timed, &segs, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	t.Segments = json.RawMessage(segs)
	return t, err
}

// FeedOriginal is the publisher's transcript file as it came in, before
// speaker labels split its segments; nil when there is none.
func (s *Store) FeedOriginal(episodeID int64) []byte {
	var b string
	if s.db.QueryRow(`SELECT CASE WHEN original_segments = '' THEN segments ELSE original_segments END FROM transcripts
		WHERE episode_id = ? AND source = ?`, episodeID, TranscriptFeed).Scan(&b) != nil {
		return nil
	}
	return []byte(b)
}

// FeedShift maps a stored publisher transcript's times onto Phon's copy
// (publisherShift); nil when they need no shift.
func (s *Store) FeedShift(episodeID int64, raw []byte) func(float64) float64 {
	var segs []struct {
		End float64 `json:"end"`
	}
	json.Unmarshal(raw, &segs)
	lastEnd := 0.0
	for _, sg := range segs {
		lastEnd = max(lastEnd, sg.End)
	}
	return s.publisherShift(episodeID, lastEnd)
}

// shiftSegments moves a publisher transcript made without the inserted ads
// onto Phon's copy (see publisherShift); unchanged otherwise.
func (s *Store) shiftSegments(episodeID int64, raw json.RawMessage) json.RawMessage {
	var segs []map[string]any
	if json.Unmarshal(raw, &segs) != nil {
		return raw
	}
	lastEnd := 0.0
	for _, sg := range segs {
		if e, ok := sg["end"].(float64); ok && e > lastEnd {
			lastEnd = e
		}
	}
	shift := s.publisherShift(episodeID, lastEnd)
	if shift == nil {
		return raw
	}
	for _, sg := range segs {
		for _, k := range []string{"start", "end"} {
			if v, ok := sg[k].(float64); ok {
				sg[k] = shift(v)
			}
		}
	}
	b, err := json.Marshal(segs)
	if err != nil {
		return raw
	}
	return b
}

// DeleteTranscript removes an episode's transcript from one source.
func (s *Store) DeleteTranscript(episodeID int64, source string) error {
	_, err := s.db.Exec(`DELETE FROM transcripts WHERE episode_id = ? AND source = ?`, episodeID, source)
	return err
}

// EpisodeDetail is what the background detail jobs need of an episode. It is
// read without a user check: never hand it to a client as is.
type EpisodeDetail struct {
	ShowID   int64
	Meta     []byte  // the stored feed item as JSON (chapters, transcripts, social_interact, ...)
	Notes    string  // the description (show notes), HTML kept
	Duration float64 // seconds, 0 when unknown
	Language string  // the show's language
	Private  bool    // the show's feed carries a personal token
}

// EpisodeDetailSource returns an episode's metadata and show notes for the
// detail jobs. ErrNotFound when the episode does not exist.
func (s *Store) EpisodeDetailSource(episodeID int64) (EpisodeDetail, error) {
	var d EpisodeDetail
	var meta string
	err := s.db.QueryRow(`SELECT e.show_id, e.meta, e.description, e.duration, s.language, s.private
		FROM episodes e JOIN shows s ON s.id = e.show_id WHERE e.id = ?`, episodeID).
		Scan(&d.ShowID, &meta, &d.Notes, &d.Duration, &d.Language, &d.Private)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	d.Meta = []byte(meta)
	return d, err
}

// SourceChapters returns the chapters stored for an episode from one source,
// in start order, as they were given to ReplaceChapters. Jobs use it to leave
// unchanged chapters alone: replacing them would drop users' choices.
func (s *Store) SourceChapters(episodeID int64, source string) ([]NewChapter, error) {
	rows, err := s.db.Query(`SELECT kind, title, start, "end", url, image_url, coalesce(fingerprint_id, 0), confidence, location
		FROM chapters WHERE episode_id = ? AND source = ? AND owner_id = 0 ORDER BY start, id`, episodeID, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NewChapter
	for rows.Next() {
		var c NewChapter
		var loc string
		if err := rows.Scan(&c.Kind, &c.Title, &c.Start, &c.End, &c.URL, &c.ImageURL, &c.FingerprintID, &c.Confidence, &loc); err != nil {
			return nil, err
		}
		c.Location = parseLocation(loc)
		out = append(out, c)
	}
	return out, rows.Err()
}

// PutFixes stores our transcript with name fixes applied, keeping the
// segments as first recognised and adding to the fixes already there.
// created_at is unchanged, so chapters and sponsors made from it stand.
// PutFixes is putFixesTx plus an episode event for open players.
// base is the segments the fixes were applied to: ErrChanged if they are not
// the stored ones any more.
func (s *Store) PutFixes(episodeID int64, base, segmentsJSON []byte, fixes []TranscriptFix) error {
	if err := s.putFixesTx(episodeID, base, segmentsJSON, fixes); err != nil {
		return err
	}
	s.episodeEvent(episodeID, "fixes")
	return nil
}

func (s *Store) putFixesTx(episodeID int64, base, segmentsJSON []byte, fixes []TranscriptFix) error {
	// One transaction, so two fix runs cannot each append to the old list.
	return s.tx(func(tx *sql.Tx) error {
		var raw, cur string
		if err := tx.QueryRow(`SELECT fixes, segments FROM transcripts WHERE episode_id = ? AND source = ?`, episodeID, TranscriptSTT).Scan(&raw, &cur); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if cur != string(base) {
			return ErrChanged
		}
		var all []TranscriptFix
		json.Unmarshal([]byte(raw), &all)
		all = append(all, fixes...)
		b, _ := json.Marshal(all)
		_, err := tx.Exec(`UPDATE transcripts SET
			original_segments = CASE WHEN original_segments = '' THEN segments ELSE original_segments END,
			segments = ?, fixes = ? WHERE episode_id = ? AND source = ?`, string(segmentsJSON), string(b), episodeID, TranscriptSTT)
		return err
	})
}

// UndoFixes puts our transcript back as recognised. ErrNotFound when it
// has no fixes.
// UndoFixes is undoFixesTx plus an episode event for open players.
func (s *Store) UndoFixes(episodeID int64) error {
	if err := s.undoFixesTx(episodeID); err != nil {
		return err
	}
	s.episodeEvent(episodeID, "fixes")
	return nil
}

func (s *Store) undoFixesTx(episodeID int64) error {
	res, err := s.db.Exec(`UPDATE transcripts SET segments = original_segments, original_segments = '', fixes = '[]'
		WHERE episode_id = ? AND source = ? AND original_segments != ''`, episodeID, TranscriptSTT)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// BackfillProfanity counts swear words for episodes whose transcript was
// stored before the count existed.
func (s *Store) BackfillProfanity() {
	rows, err := s.db.Query(`SELECT DISTINCT t.episode_id FROM transcripts t JOIN episodes e ON e.id = t.episode_id WHERE e.profanity_count IS NULL`)
	if err != nil {
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		s.RefreshProfanity(id)
	}
}

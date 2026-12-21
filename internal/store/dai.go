// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"sort"
)

// DAISpan is inserted audio in Phon's copy of an episode, in source seconds.
type DAISpan struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// DAIResult is what ad detection found for an episode's current copy.
type DAIResult struct {
	EpisodeID int64
	ShowID    int64
	AssetSHA  string
	Method    string // identical | diff | library | skipped | unrelated
	Spans     []DAISpan
	CheckedAt int64
}

// PutDAIResult stores an episode's detection result.
func (s *Store) PutDAIResult(r DAIResult) error {
	if r.Spans == nil {
		r.Spans = []DAISpan{}
	}
	spans, _ := json.Marshal(r.Spans)
	_, err := s.db.Exec(`INSERT INTO dai_results (episode_id, show_id, asset_sha, method, spans, checked_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(episode_id) DO UPDATE SET show_id = excluded.show_id, asset_sha = excluded.asset_sha, method = excluded.method, spans = excluded.spans, checked_at = excluded.checked_at`,
		r.EpisodeID, r.ShowID, r.AssetSHA, r.Method, string(spans), s.now())
	return err
}

// DAIResultFor returns an episode's detection result, ErrNotFound if not checked.
func (s *Store) DAIResultFor(episodeID int64) (DAIResult, error) {
	r := DAIResult{EpisodeID: episodeID}
	var spans string
	err := s.db.QueryRow(`SELECT show_id, asset_sha, method, spans, checked_at FROM dai_results WHERE episode_id = ?`, episodeID).
		Scan(&r.ShowID, &r.AssetSHA, &r.Method, &spans, &r.CheckedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	json.Unmarshal([]byte(spans), &r.Spans)
	return r, err
}

// RecentDAIMethods returns the methods of a show's last n checked episodes, newest first.
func (s *Store) RecentDAIMethods(showID int64, n int) ([]string, error) {
	rows, err := s.db.Query(`SELECT method FROM dai_results WHERE show_id = ? AND method != 'skipped' ORDER BY checked_at DESC LIMIT ?`, showID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var m string
		rows.Scan(&m)
		out = append(out, m)
	}
	return out, rows.Err()
}

// AdPrint is a recurring ad's audio fingerprint in a show's library.
type AdPrint struct {
	ID       int64
	Duration float64
	Data     []byte
	Seen     int
}

// AdPrints returns a show's recurring-ad fingerprints, most seen first.
func (s *Store) AdPrints(showID int64) ([]AdPrint, error) {
	rows, err := s.db.Query(`SELECT id, duration, data, seen FROM fingerprints WHERE show_id = ? AND kind = 'ad' ORDER BY seen DESC, id DESC`, showID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AdPrint
	for rows.Next() {
		var p AdPrint
		if err := rows.Scan(&p.ID, &p.Duration, &p.Data, &p.Seen); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const maxAdPrints = 150 // per show; the least seen, oldest go first

// AddAdPrint adds a recurring-ad fingerprint to a show's library.
func (s *Store) AddAdPrint(showID int64, duration float64, data []byte) (int64, error) {
	var id int64
	err := s.tx(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`INSERT INTO fingerprints (show_id, kind, label, duration, data, seen, created_at) VALUES (?, 'ad', 'Inserted ad', ?, ?, 1, ?) RETURNING id`,
			showID, duration, data, s.now()).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM fingerprints WHERE id IN (SELECT id FROM fingerprints WHERE show_id = ? AND kind = 'ad' ORDER BY seen DESC, id DESC LIMIT -1 OFFSET ?)`, showID, maxAdPrints)
		return err
	})
	return id, err
}

// SawAdPrint counts another episode a recurring ad was found in.
func (s *Store) SawAdPrint(id int64) error {
	_, err := s.db.Exec(`UPDATE fingerprints SET seen = seen + 1 WHERE id = ?`, id)
	return err
}

// EpisodeListeners returns the users who can see an episode: subscribers of
// its show and anyone with it in a list.
func (s *Store) EpisodeListeners(episodeID int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT user_id FROM subscriptions WHERE show_id = (SELECT show_id FROM episodes WHERE id = ?)
		UNION SELECT user_id FROM user_episodes WHERE episode_id = ?`, episodeID, episodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		out = append(out, id)
	}
	return out, rows.Err()
}

// publisherShift maps times on the publisher's timeline to Phon's copy, when
// the publisher's chapters or transcript were made without the inserted ads:
// their last time (lastEnd) then fits the copy's length minus the ads better
// than its full length. Nil when no shift applies.
func (s *Store) publisherShift(episodeID int64, lastEnd float64) func(float64) float64 {
	if lastEnd <= 0 {
		return nil
	}
	r, err := s.DAIResultFor(episodeID)
	if err != nil || len(r.Spans) == 0 {
		return nil
	}
	a, err := s.Asset(episodeID)
	if err != nil || a.Duration <= 0 || a.SHA256 != r.AssetSHA {
		return nil
	}
	spans := append([]DAISpan(nil), r.Spans...)
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	inserted := 0.0
	for _, sp := range spans {
		inserted += sp.End - sp.Start
	}
	if inserted < 5 || math.Abs(lastEnd-(a.Duration-inserted))+2 >= math.Abs(lastEnd-a.Duration) {
		return nil // the publisher's times already include the ads (or cannot tell)
	}
	return func(t float64) float64 {
		w := t
		for _, sp := range spans {
			if sp.Start <= w+0.01 {
				w += sp.End - sp.Start
			} else {
				break
			}
		}
		return w
	}
}

// ShowLooksStatic reports whether a show's last three second fetches were
// byte-identical to Phon's copy within the last 14 days: no dynamic ads, so
// a new episode's second fetch can be skipped (the library still runs).
func (s *Store) ShowLooksStatic(showID int64) bool {
	rows, err := s.db.Query(`SELECT method, checked_at FROM dai_results WHERE show_id = ? AND method NOT IN ('skipped', 'library') ORDER BY checked_at DESC LIMIT 3`, showID)
	if err != nil {
		return false
	}
	defer rows.Close()
	n := 0
	var newest int64
	for rows.Next() {
		var m string
		var at int64
		rows.Scan(&m, &at)
		if m != "identical" {
			return false
		}
		if n == 0 {
			newest = at
		}
		n++
	}
	return n == 3 && s.now()-newest < 14*24*3600_000
}

// DetectedChapters returns an episode's detected chapters of one kind, by start.
func (s *Store) DetectedChapters(episodeID int64, kind string) ([]NewChapter, error) {
	rows, err := s.db.Query(`SELECT kind, title, start, "end", coalesce(fingerprint_id, 0), confidence FROM chapters
		WHERE episode_id = ? AND source = 'detected' AND kind = ? ORDER BY start`, episodeID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NewChapter
	for rows.Next() {
		var c NewChapter
		if err := rows.Scan(&c.Kind, &c.Title, &c.Start, &c.End, &c.FingerprintID, &c.Confidence); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ReplaceDetected replaces an episode's detected chapters of one kind,
// leaving other detected kinds (sponsors, jingles) alone.
// ReplaceDetected is replaceDetectedTx plus an episode event for open players.
func (s *Store) ReplaceDetected(episodeID int64, kind string, chapters []NewChapter) error {
	if err := s.replaceDetectedTx(episodeID, kind, chapters); err != nil {
		return err
	}
	s.episodeEvent(episodeID, "ads")
	return nil
}

func (s *Store) replaceDetectedTx(episodeID int64, kind string, chapters []NewChapter) error {
	now := s.now()
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM chapters WHERE episode_id = ? AND source = 'detected' AND kind = ?`, episodeID, kind); err != nil {
			return err
		}
		for _, c := range chapters {
			var fp any
			if c.FingerprintID != 0 {
				fp = c.FingerprintID
			}
			if _, err := tx.Exec(`INSERT INTO chapters (episode_id, source, kind, title, start, "end", fingerprint_id, confidence, created_at)
				VALUES (?, 'detected', ?, ?, ?, ?, ?, ?, ?)`, episodeID, kind, c.Title, c.Start, c.End, fp, c.Confidence, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// UncheckedAssets returns episodes whose stored copy has no detection result
// for that copy, newest download first.
func (s *Store) UncheckedAssets(limit int) ([]int64, error) {
	rows, err := s.db.Query(`SELECT a.episode_id FROM assets a LEFT JOIN dai_results d ON d.episode_id = a.episode_id
		WHERE d.episode_id IS NULL OR d.asset_sha != a.sha256 ORDER BY a.fetched_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		out = append(out, id)
	}
	return out, rows.Err()
}

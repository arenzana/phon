// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// Chapter kinds. Ads, sponsor reads and jingles are skipped unless the user
// says otherwise; content, intros and outros play unless the user unticks them.
var defaultSkip = map[string]bool{"ad": true, "sponsor": true, "jingle": true}

// skipDefaults is defaultSkip with the user's settings applied:
// skip_inserted_ads (kind ad) and skip_sponsor_reads (kind sponsor), both
// true unless set to false.
func (s *Store) skipDefaults(userID int64) map[string]bool {
	out := map[string]bool{}
	for k, v := range defaultSkip {
		out[k] = v
	}
	var raw string
	if s.db.QueryRow(`SELECT settings FROM users WHERE id = ?`, userID).Scan(&raw) != nil {
		return out
	}
	var set struct {
		Ads      *bool `json:"skip_inserted_ads"`
		Sponsors *bool `json:"skip_sponsor_reads"`
	}
	if json.Unmarshal([]byte(raw), &set) == nil {
		if set.Ads != nil {
			out["ad"] = *set.Ads
		}
		if set.Sponsors != nil {
			out["sponsor"] = *set.Sponsors
		}
	}
	return out
}

// Chapter is a chapter as one user sees it, with the skip decision resolved.
type Chapter struct {
	ID            int64   `json:"id"`
	Source        string  `json:"source"` // feed | id3 | notes | generated | detected
	Kind          string  `json:"kind"`   // content | intro | outro | jingle | ad | sponsor
	Title         string  `json:"title"`
	Start         float64 `json:"start"`
	End           float64 `json:"end"`
	URL           string  `json:"url,omitempty"`
	ImageURL      string  `json:"image_url,omitempty"`
	FingerprintID int64   `json:"fingerprint_id,omitempty"`
	Confidence    float64 `json:"confidence"`
	Skip          bool    `json:"skip"`    // the player jumps over this chapter
	SkipWhy       string  `json:"skip_by"` // choice | rule | default
	// Held says why a sponsor chapter plays although sponsor reads are
	// skipped: marker | no_cue | short (sponsorcheck.go). Empty otherwise.
	Held string `json:"held,omitempty"`
	// Location is the place the chapter is about (Podcasting 2.0 chapters), when known.
	Location *ChapterLocation `json:"location,omitempty"`
}

// ChapterLocation is a chapter's place: a name, and coordinates and an
// OpenStreetMap id when the publisher gave them.
type ChapterLocation struct {
	Name string  `json:"name,omitempty"`
	Geo  string  `json:"geo,omitempty"` // geo: URI as published
	OSM  string  `json:"osm,omitempty"`
	Lat  float64 `json:"lat,omitempty"`
	Lon  float64 `json:"lon,omitempty"`
}

func locationJSON(l *ChapterLocation) string {
	if l == nil {
		return ""
	}
	b, _ := json.Marshal(l)
	return string(b)
}

func parseLocation(s string) *ChapterLocation {
	if s == "" {
		return nil
	}
	var l ChapterLocation
	if json.Unmarshal([]byte(s), &l) != nil {
		return nil
	}
	return &l
}

// SkipRule is a remembered per-show choice.
type SkipRule struct {
	ID        int64  `json:"id"`
	ShowID    int64  `json:"show_id"`
	Matcher   string `json:"matcher"` // kind | fingerprint | title
	Value     string `json:"value"`
	Action    string `json:"action"` // skip | keep | none (rule withdrawn)
	UpdatedAt int64  `json:"updated_at"`
	Seq       int64  `json:"seq"`
}

// Choice is a tick or untick on one chapter of one episode.
type Choice struct {
	ChapterID int64  `json:"chapter_id"`
	Action    string `json:"action"` // skip | keep
	UpdatedAt int64  `json:"updated_at"`
	Seq       int64  `json:"seq"`
}

// NewChapter is a chapter to store, on the source timeline.
type NewChapter struct {
	Kind, Title, URL, ImageURL string
	Start, End                 float64
	FingerprintID              int64
	Confidence                 float64
	Location                   *ChapterLocation
}

// ReplaceChapters replaces an episode's chapters from one source. Choices
// made on the replaced chapters go with them; per-show rules still apply.
// ReplaceChapters is replaceChaptersTx plus an episode event for open players.
func (s *Store) ReplaceChapters(episodeID int64, source string, chapters []NewChapter) error {
	if err := s.replaceChaptersTx(episodeID, source, chapters); err != nil {
		return err
	}
	s.episodeEvent(episodeID, chapterWhat(source))
	return nil
}

func (s *Store) replaceChaptersTx(episodeID int64, source string, chapters []NewChapter) error {
	return s.replaceChaptersOwner(0, episodeID, source, chapters)
}

// replaceChaptersOwner replaces the shared chapters of a source (owner 0)
// or one user's own.
func (s *Store) replaceChaptersOwner(ownerID, episodeID int64, source string, chapters []NewChapter) error {
	now := s.now()
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM chapters WHERE episode_id = ? AND source = ? AND owner_id = ?`, episodeID, source, ownerID); err != nil {
			return err
		}
		for _, c := range chapters {
			kind := c.Kind
			if kind == "" {
				kind = "content"
			}
			conf := c.Confidence
			if conf == 0 {
				conf = 1
			}
			var fp any
			if c.FingerprintID != 0 {
				fp = c.FingerprintID
			}
			if _, err := tx.Exec(`INSERT INTO chapters (episode_id, source, kind, title, start, "end", url, image_url, fingerprint_id, confidence, location, created_at, owner_id)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, episodeID, source, kind, c.Title, c.Start, c.End, c.URL, c.ImageURL, fp, conf, locationJSON(c.Location), now, ownerID); err != nil {
				return err
			}
		}
		return nil
	})
}

// TitleKey normalises a chapter title for matching across episodes: case,
// punctuation and numbers are dropped, so "Sponsor #3" matches "sponsor".
func TitleKey(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		if unicode.IsLetter(r) {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), " ") {
			b.WriteByte(' ')
		}
	}
	return strings.TrimSpace(b.String())
}

// Chapters returns an episode's chapters for a user with the skip decision
// resolved. Precedence: a choice on this chapter, then the show's rules
// (fingerprint, then title, then kind), then the default for the kind.
//
// Publisher chapters (feed, id3, notes) take precedence over generated ones as
// the table of contents; detected segments (ads, sponsors, jingles) are always
// included alongside.
func (s *Store) Chapters(userID, episodeID int64) ([]Chapter, error) {
	var showID int64
	var private bool
	var showLink, feedHost string
	err := s.db.QueryRow(`SELECT e.show_id, s.private, s.link, s.feed_host FROM episodes e JOIN shows s ON s.id = e.show_id
		LEFT JOIN user_episodes ue ON ue.episode_id = e.id AND ue.user_id = ?
		WHERE e.id = ?`+canSee, userID, episodeID, userID).Scan(&showID, &private, &showLink, &feedHost)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rules, err := s.skipRules(`user_id = ? AND show_id = ? AND action != 'none'`, userID, showID)
	if err != nil {
		return nil, err
	}
	rule := map[string]string{}
	for _, r := range rules {
		rule[r.Matcher+":"+r.Value] = r.Action
	}
	defaults := s.skipDefaults(userID)
	// Shared chapters, plus the user's own (made with their own AI key)
	// for a source nobody shared.
	rows, err := s.db.Query(`SELECT c.id, c.source, c.kind, c.title, c.start, c."end", c.url, c.image_url, coalesce(c.fingerprint_id, 0), c.confidence,
		coalesce(ch.action, ''), c.location
		FROM chapters c LEFT JOIN chapter_choices ch ON ch.chapter_id = c.id AND ch.user_id = ?
		WHERE c.episode_id = ? AND (c.owner_id = 0 OR (c.owner_id = ? AND NOT EXISTS (
			SELECT 1 FROM chapters x WHERE x.episode_id = c.episode_id AND x.source = c.source AND x.owner_id = 0)))
		ORDER BY c.start, c.id`, userID, episodeID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []Chapter
	best := ""
	rank := map[string]int{"feed": 4, "id3": 3, "notes": 2, "generated": 1}
	for rows.Next() {
		var c Chapter
		var choice, loc string
		if err := rows.Scan(&c.ID, &c.Source, &c.Kind, &c.Title, &c.Start, &c.End, &c.URL, &c.ImageURL, &c.FingerprintID, &c.Confidence, &choice, &loc); err != nil {
			return nil, err
		}
		c.Location = parseLocation(loc)
		c.Skip, c.SkipWhy = defaults[c.Kind], "default"
		byKind := true // decided by the kind (default or a show-wide kind rule): the sponsor check applies
		for _, key := range []string{"kind:" + c.Kind, "title:" + TitleKey(c.Title), "fingerprint:" + strconv.FormatInt(c.FingerprintID, 10)} {
			if key == "title:" || key == "fingerprint:0" {
				continue
			}
			if a, ok := rule[key]; ok {
				c.Skip, c.SkipWhy = a == "skip", "rule"
				byKind = strings.HasPrefix(key, "kind:")
			}
		}
		if !byKind {
			c.Held = "-" // a title or fingerprint rule: not for the sponsor check
		}
		if choice != "" {
			c.Skip, c.SkipWhy = choice == "skip", "choice"
		}
		if rank[c.Source] > rank[best] {
			best = c.Source
		}
		all = append(all, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Publisher chapters made without the inserted ads move around them.
	lastEnd := 0.0
	for _, c := range all {
		if c.Source == "feed" {
			lastEnd = math.Max(lastEnd, c.End)
		}
	}
	shift := s.publisherShift(episodeID, lastEnd)
	out := []Chapter{}
	for _, c := range all {
		if c.Source == "detected" || c.Source == ChapterSourceSponsor || c.Source == best {
			if shift != nil && c.Source == "feed" {
				c.Start = shift(c.Start)
				if c.End > 0 {
					c.End = shift(c.End)
				}
			}
			out = append(out, c)
		}
	}
	s.closeChapterEnds(episodeID, out, best)
	// Sponsor chapters must look like real reads before they are skipped by kind.
	own, text := showDomains(showLink, feedHost), s.spanTexter(episodeID)
	for i := range out {
		c := &out[i]
		if c.Kind == "sponsor" && c.Skip && c.SkipWhy != "choice" && c.Held == "" {
			if why := sponsorHeld(*c, private, own, text); why != "" {
				c.Skip, c.Held = false, why
				if c.SkipWhy == "rule" {
					c.SkipWhy = "default"
				}
			}
		}
		if c.Held == "-" {
			c.Held = ""
		}
	}
	return mergeSponsorSpans(out), nil
}

// closeChapterEnds gives every table-of-contents chapter (source best) an
// end: one with none (end 0, as generated chapters and a last embedded
// chapter without an end time are stored) ends where the next one of the
// same source begins, and the last at the episode's end. The end stays 0
// only for a last chapter while the episode's length is still unknown.
// Detected ads and sponsor reads always have their own end.
func (s *Store) closeChapterEnds(episodeID int64, cs []Chapter, best string) {
	if best == "" {
		return
	}
	var toc []int
	for i, c := range cs {
		if c.Source == best {
			toc = append(toc, i)
		}
	}
	length := -1.0 // looked up once, when needed
	for n, i := range toc {
		c := &cs[i]
		if c.End > c.Start {
			continue
		}
		c.End = 0
		if n+1 < len(toc) {
			if next := cs[toc[n+1]].Start; next > c.Start {
				c.End = next
			}
			continue
		}
		if length < 0 {
			length = s.episodeLength(episodeID)
		}
		if length > c.Start {
			c.End = length
		}
	}
}

// episodeLength is the length of the server's copy, else the duration the
// feed gave, else 0.
func (s *Store) episodeLength(episodeID int64) float64 {
	var d float64
	if s.db.QueryRow(`SELECT coalesce((SELECT duration FROM assets WHERE episode_id = e.id AND duration > 0), e.duration)
		FROM episodes e WHERE e.id = ?`, episodeID).Scan(&d) != nil {
		return 0
	}
	return d
}

// SetChapterSkip records a user's tick (skip=false) or untick (skip=true) on a
// chapter. When the user's subscription remembers skips (the default), the
// choice also becomes a rule for the show, keyed by the most specific thing
// that will recur: the fingerprint for recurring audio, the kind for ads,
// sponsors and jingles, the title otherwise.
func (s *Store) SetChapterSkip(userID, chapterID int64, skip bool) error {
	_, err := s.SetChapterSkipAt(userID, chapterID, skip, 0)
	return err
}

// SetChapterSkipAt is SetChapterSkip for a choice made at time at (Unix ms;
// 0 = now). A choice older than the chapter's current one is ignored, and
// it never replaces a rule for the show changed after it. It reports
// whether the choice was applied.
func (s *Store) SetChapterSkipAt(userID, chapterID int64, skip bool, at int64) (bool, error) {
	action := "keep"
	if skip {
		action = "skip"
	}
	now := s.changeTime(at)
	applied := false
	err := s.tx(func(tx *sql.Tx) error {
		var episodeID, showID, fp int64
		var kind, title string
		err := tx.QueryRow(`SELECT c.episode_id, e.show_id, c.kind, c.title, coalesce(c.fingerprint_id, 0)
			FROM chapters c JOIN episodes e ON e.id = c.episode_id
			WHERE c.id = ? AND c.owner_id IN (0, ?)`, chapterID, userID).Scan(&episodeID, &showID, &kind, &title, &fp)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := canSeeTx(tx, userID, episodeID); err != nil {
			return err
		}
		var prevAt int64
		err = tx.QueryRow(`SELECT updated_at FROM chapter_choices WHERE user_id = ? AND chapter_id = ?`, userID, chapterID).Scan(&prevAt)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if prevAt > now {
			return nil
		}
		applied = true
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO chapter_choices (user_id, chapter_id, action, updated_at, seq) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(user_id, chapter_id) DO UPDATE SET action = excluded.action, updated_at = excluded.updated_at, seq = excluded.seq`,
			userID, chapterID, action, now, seq); err != nil {
			return err
		}
		remember := true // a user without a subscription (episode still queued) keeps the default
		err = tx.QueryRow(`SELECT remember_skips FROM subscriptions WHERE user_id = ? AND show_id = ?`, userID, showID).Scan(&remember)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !remember {
			return nil
		}
		matcher, value := "title", TitleKey(title)
		switch {
		case fp != 0:
			matcher, value = "fingerprint", strconv.FormatInt(fp, 10)
		case kind != "content":
			matcher, value = "kind", kind
		case value == "":
			return nil // an untitled content chapter has nothing that recurs
		}
		return upsertRuleTx(tx, userID, showID, matcher, value, action, now, seq)
	})
	return applied && err == nil, err
}

// upsertRuleTx sets a rule, unless it was changed after now (an older
// offline choice arriving late).
func upsertRuleTx(tx *sql.Tx, userID, showID int64, matcher, value, action string, now, seq int64) error {
	_, err := tx.Exec(`INSERT INTO skip_rules (user_id, show_id, matcher, value, action, updated_at, seq) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, show_id, matcher, value) DO UPDATE SET action = excluded.action, updated_at = excluded.updated_at, seq = excluded.seq
		WHERE skip_rules.updated_at <= excluded.updated_at`,
		userID, showID, matcher, value, action, now, seq)
	return err
}

// SetSkipRule creates, changes or withdraws (action "none") a per-show rule directly.
func (s *Store) SetSkipRule(userID, showID int64, matcher, value, action string) error {
	switch matcher {
	case "kind", "fingerprint":
	case "title":
		value = TitleKey(value)
	default:
		return fmt.Errorf("unknown matcher %q", matcher)
	}
	if action != "skip" && action != "keep" && action != "none" {
		return fmt.Errorf("unknown action %q", action)
	}
	if value == "" {
		return fmt.Errorf("empty rule value")
	}
	return s.tx(func(tx *sql.Tx) error {
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		return upsertRuleTx(tx, userID, showID, matcher, value, action, s.now(), seq)
	})
}

// SkipRules lists a user's live rules for a show.
func (s *Store) SkipRules(userID, showID int64) ([]SkipRule, error) {
	return s.skipRules(`user_id = ? AND show_id = ? AND action != 'none'`, userID, showID)
}

func (s *Store) skipRules(where string, args ...any) ([]SkipRule, error) {
	rows, err := s.db.Query(`SELECT id, show_id, matcher, value, action, updated_at, seq FROM skip_rules WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SkipRule{}
	for rows.Next() {
		var r SkipRule
		if err := rows.Scan(&r.ID, &r.ShowID, &r.Matcher, &r.Value, &r.Action, &r.UpdatedAt, &r.Seq); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) choices(userID, since int64) ([]Choice, error) {
	rows, err := s.db.Query(`SELECT chapter_id, action, updated_at, seq FROM chapter_choices WHERE user_id = ? AND seq > ? ORDER BY seq`, userID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Choice{}
	for rows.Next() {
		var c Choice
		if err := rows.Scan(&c.ChapterID, &c.Action, &c.UpdatedAt, &c.Seq); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

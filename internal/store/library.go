// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Show is a show as one subscriber sees it.
type Show struct {
	ID            int64           `json:"id"`
	Title         string          `json:"title"`
	Author        string          `json:"author"`
	Description   string          `json:"description,omitempty"`
	Link          string          `json:"link,omitempty"`
	ImageURL      string          `json:"image_url"`
	Language      string          `json:"language,omitempty"`
	Medium        string          `json:"medium,omitempty"`
	Private       bool            `json:"private"`
	Palette       json.RawMessage `json:"palette,omitempty"`
	Meta          json.RawMessage `json:"meta,omitempty"`
	Frequency     *Frequency      `json:"frequency,omitempty"` // Library and show page only
	LastEpisodeAt int64           `json:"last_episode_at"`
	// Status is active, dormant (no episode for max(90 days, 4x its usual gap))
	// or finished (podcast:complete). CheckInterval is how often a dormant or
	// finished show is polled, in seconds; 0 for an active one.
	Status        string `json:"status"`
	CheckInterval int64  `json:"check_interval,omitempty"`
	LastError     string `json:"last_error,omitempty"`
	Unplayed      int    `json:"unplayed"`
	Episodes      int    `json:"episodes"`
	Subscription

	userID int64 // the subscriber, for PlayShare
}

// Subscription holds a user's per-show settings.
type Subscription struct {
	SendsToQueue  bool            `json:"sends_to_queue"`
	RememberSkips bool            `json:"remember_skips"`
	Notify        bool            `json:"notify"`
	Audio         json.RawMessage `json:"audio,omitempty"` // null = user default
	// SoundProcessing and SkipSilences are the show's own values (null =
	// follow the person's default); the Effective ones are resolved against
	// the default, so clients need not repeat the fallback.
	SoundProcessing          *bool    `json:"sound_processing"`
	SkipSilences             *bool    `json:"skip_silences"`
	EffectiveSoundProcessing bool     `json:"effective_sound_processing"`
	EffectiveSkipSilences    bool     `json:"effective_skip_silences"`
	Tags                     []string `json:"tags"`
	SubscribedAt             int64    `json:"subscribed_at"`
	// Prepare is "Prepare new episodes": auto (learned), always or never.
	Prepare string `json:"prepare"`
	// PlayShare is the learned share of new episodes this person plays,
	// 0..1; left out until the show has four delivered episodes to judge by.
	PlayShare *float64 `json:"play_share,omitempty"`
}

// Subscribe links a user to a show. seed asks for the newest episode to be
// put in the Inbox: immediately when the show already has episodes, otherwise
// at its first fetch. Subscribing twice is a no-op.
func (s *Store) Subscribe(userID, showID int64, seed bool) error {
	now := s.now()
	return s.tx(func(tx *sql.Tx) error {
		var fetched int64
		if err := tx.QueryRow(`SELECT last_ok_at FROM shows WHERE id = ?`, showID).Scan(&fetched); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT OR IGNORE INTO subscriptions (user_id, show_id, seed, created_at, seq) VALUES (?, ?, ?, ?, ?)`,
			userID, showID, b2i(seed && fetched == 0), now, seq)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 || !seed || fetched == 0 {
			return nil
		}
		var ep int64
		err = tx.QueryRow(`SELECT id FROM episodes WHERE show_id = ? AND gone = 0 ORDER BY published_at DESC LIMIT 1`, showID).Scan(&ep)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var existing int
		if err := tx.QueryRow(`SELECT count(*) FROM user_episodes WHERE user_id = ? AND episode_id = ?`, userID, ep).Scan(&existing); err != nil || existing > 0 {
			return err
		}
		return setStateTx(tx, userID, ep, "inbox", 0, now)
	})
}

// Unsubscribe removes the subscription and the user's Inbox entries for the
// show. Queued and played episodes, positions and skip rules are kept.
func (s *Store) Unsubscribe(userID, showID int64) error {
	return s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM subscriptions WHERE user_id = ? AND show_id = ?`, userID, showID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE user_episodes SET state = 'dismissed', state_at = ?, seq = ?
			WHERE user_id = ? AND state IN ('inbox', 'snoozed') AND episode_id IN (SELECT id FROM episodes WHERE show_id = ?)`,
			s.now(), seq, userID, showID)
		return err
	})
}

// SubscriptionPatch changes per-show settings; nil fields are left alone.
type SubscriptionPatch struct {
	SendsToQueue  *bool        `json:"sends_to_queue"`
	RememberSkips *bool        `json:"remember_skips"`
	Notify        *bool        `json:"notify"`
	Audio         OptionalJSON `json:"audio"` // JSON null clears the override
	// SoundProcessing and SkipSilences: true, false, or null to follow the
	// person's default.
	SoundProcessing OptionalJSON `json:"sound_processing"`
	SkipSilences    OptionalJSON `json:"skip_silences"`
	Tags            *[]string    `json:"tags"`
	Prepare         *string      `json:"prepare"`
	// At is when the device made the change (Unix ms; 0 = now). Each field
	// keeps its own time: a field changed later elsewhere keeps that value.
	At int64 `json:"at"`
}

// OptionalJSON tells "absent" from "null" in a PATCH body: a pointer would
// turn both into nil.
type OptionalJSON struct {
	Set bool
	Raw json.RawMessage
}

func (o *OptionalJSON) UnmarshalJSON(b []byte) error {
	o.Set = true
	o.Raw = append(o.Raw[:0], b...)
	return nil
}

func (s *Store) UpdateSubscription(userID, showID int64, p SubscriptionPatch) error {
	_, err := s.PatchSubscription(userID, showID, p)
	return err
}

// PatchSubscription changes a user's per-show settings, field by field: a
// field whose current value is newer than p.At is left alone. It reports
// whether any field changed.
func (s *Store) PatchSubscription(userID, showID int64, p SubscriptionPatch) (bool, error) {
	at := s.changeTime(p.At)
	applied := false
	err := s.tx(func(tx *sql.Tx) error {
		var timesJSON string
		err := tx.QueryRow(`SELECT settings_times FROM subscriptions WHERE user_id = ? AND show_id = ?`, userID, showID).Scan(&timesJSON)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		times := map[string]int64{}
		json.Unmarshal([]byte(timesJSON), &times)
		var sets []string
		var args []any
		add := func(col string, v any) {
			if times[col] > at {
				return // changed later elsewhere
			}
			times[col] = at
			sets = append(sets, col+" = ?")
			args = append(args, v)
		}
		if p.SendsToQueue != nil {
			add("sends_to_queue", b2i(*p.SendsToQueue))
		}
		if p.RememberSkips != nil {
			add("remember_skips", b2i(*p.RememberSkips))
		}
		if p.Notify != nil {
			add("notify", b2i(*p.Notify))
		}
		if p.Audio.Set {
			a := string(p.Audio.Raw)
			if a == "null" {
				a = ""
			} else if !json.Valid(p.Audio.Raw) {
				return fmt.Errorf("audio settings are not valid JSON")
			}
			add("audio", a)
		}
		for _, f := range []struct {
			col string
			v   OptionalJSON
		}{{"sound_processing", p.SoundProcessing}, {"skip_silences", p.SkipSilences}} {
			if !f.v.Set {
				continue
			}
			switch strings.TrimSpace(string(f.v.Raw)) {
			case "null":
				add(f.col, nil)
			case "true":
				add(f.col, 1)
			case "false":
				add(f.col, 0)
			default:
				return fmt.Errorf("%s must be true, false or null", f.col)
			}
		}
		if p.Tags != nil {
			b, _ := json.Marshal(cleanTags(*p.Tags))
			add("tags", string(b))
		}
		if p.Prepare != nil {
			if err := validPrepare(*p.Prepare); err != nil {
				return err
			}
			add("prepare", *p.Prepare)
		}
		if len(sets) == 0 {
			return nil
		}
		seq, err := bumpSeq(tx, userID)
		if err != nil {
			return err
		}
		t, _ := json.Marshal(times)
		sets = append(sets, "settings_times = ?", "seq = ?")
		args = append(args, string(t), seq, userID, showID)
		if _, err := tx.Exec(`UPDATE subscriptions SET `+strings.Join(sets, ", ")+` WHERE user_id = ? AND show_id = ?`, args...); err != nil {
			return err
		}
		applied = true
		return nil
	})
	return applied && err == nil, err
}

func cleanTags(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range in {
		t = strings.TrimSpace(t)
		if t == "" || len(t) > 40 || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	return out
}

var showCols = `s.id, s.title, s.author, s.description, s.link, s.image_url, s.language, s.medium, s.private, s.palette, s.meta,
	s.last_episode_at, s.last_error,
	(SELECT count(*) FROM episodes e WHERE e.show_id = s.id AND e.gone = 0),
	(SELECT count(*) FROM episodes e WHERE e.show_id = s.id AND e.gone = 0
		AND NOT EXISTS (SELECT 1 FROM user_episodes ue WHERE ue.user_id = sub.user_id AND ue.episode_id = e.id AND ue.state IN ('played', 'dismissed'))),
	sub.sends_to_queue, sub.remember_skips, sub.notify, sub.audio, sub.tags, sub.created_at, sub.prepare, sub.user_id,
	sub.sound_processing, sub.skip_silences, ` +
	effectiveSound("sub", "sub.user_id", "sound_processing", DefaultSoundProcessing) + `, ` +
	effectiveSound("sub", "sub.user_id", "skip_silences", DefaultSkipSilences)

func scanShow(row interface{ Scan(...any) error }, withDetail bool) (Show, error) {
	var sh Show
	var palette, meta, audio, tags string
	var proc, skip sql.NullBool
	err := row.Scan(&sh.ID, &sh.Title, &sh.Author, &sh.Description, &sh.Link, &sh.ImageURL, &sh.Language, &sh.Medium, &sh.Private,
		&palette, &meta, &sh.LastEpisodeAt, &sh.LastError, &sh.Episodes, &sh.Unplayed,
		&sh.SendsToQueue, &sh.RememberSkips, &sh.Notify, &audio, &tags, &sh.SubscribedAt, &sh.Prepare, &sh.userID,
		&proc, &skip, &sh.EffectiveSoundProcessing, &sh.EffectiveSkipSilences)
	if err != nil {
		return sh, err
	}
	if proc.Valid {
		sh.SoundProcessing = &proc.Bool
	}
	if skip.Valid {
		sh.SkipSilences = &skip.Bool
	}
	if palette != "" {
		sh.Palette = json.RawMessage(palette)
	}
	if audio != "" {
		sh.Audio = json.RawMessage(audio)
	}
	sh.Tags = []string{}
	json.Unmarshal([]byte(tags), &sh.Tags)
	if withDetail {
		sh.Meta = clientShowMeta(meta)
	} else {
		sh.Description, sh.Link = "", ""
	}
	return sh, nil
}

// Library lists the shows a user subscribes to, by title.
func (s *Store) Library(userID int64) ([]Show, error) {
	rows, err := s.db.Query(`SELECT `+showCols+` FROM subscriptions sub JOIN shows s ON s.id = sub.show_id
		WHERE sub.user_id = ? ORDER BY s.title COLLATE NOCASE`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Show{}
	for rows.Next() {
		// With metadata: Library and Search show update frequency and podroll.
		sh, err := scanShow(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	s.frequencies(out)
	s.playShares(out)
	return out, nil
}

// SubscribedShow returns one show with its full metadata; ErrNotFound unless
// the user subscribes to it.
func (s *Store) SubscribedShow(userID, showID int64) (Show, error) {
	sh, err := scanShow(s.db.QueryRow(`SELECT `+showCols+` FROM subscriptions sub JOIN shows s ON s.id = sub.show_id
		WHERE sub.user_id = ? AND s.id = ?`, userID, showID), true)
	if errors.Is(err, sql.ErrNoRows) {
		return sh, ErrNotFound
	}
	if err == nil {
		one := []Show{sh}
		s.frequencies(one)
		s.playShares(one)
		sh = one[0]
	}
	return sh, err
}

// FeedURLForOwner returns a show's feed URL to a subscriber (for OPML export).
func (s *Store) FeedURLForOwner(userID, showID int64) (string, error) {
	var enc []byte
	err := s.db.QueryRow(`SELECT s.feed_url_enc FROM subscriptions sub JOIN shows s ON s.id = sub.show_id
		WHERE sub.user_id = ? AND s.id = ?`, userID, showID).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return s.open(enc)
}

// FollowedShowID returns the id of the user's subscribed show with this
// feed URL or podcast:guid, or 0 (directory results and podroll entries
// link to the show page when it is already followed).
func (s *Store) FollowedShowID(userID int64, feedURL, guid string) int64 {
	var id int64
	if feedURL != "" {
		s.db.QueryRow(`SELECT s.id FROM shows s JOIN subscriptions sub ON sub.show_id = s.id WHERE sub.user_id = ? AND s.feed_key = ?`, userID, FeedKey(feedURL)).Scan(&id)
	}
	if id == 0 && guid != "" {
		s.db.QueryRow(`SELECT s.id FROM shows s JOIN subscriptions sub ON sub.show_id = s.id WHERE sub.user_id = ? AND s.podcast_guid = ?`, userID, guid).Scan(&id)
	}
	return id
}

// playShares fills each show's learned play share for its subscriber.
func (s *Store) playShares(shows []Show) {
	for i := range shows {
		if share, n, err := s.PlayShare(shows[i].userID, shows[i].ID, 0); err == nil && n >= shareMin {
			v := share
			shows[i].PlayShare = &v
		}
	}
}

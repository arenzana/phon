// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// EnsureShow returns the show for a feed URL, creating it (due for an
// immediate fetch) when it is new.
func (s *Store) EnsureShow(feedURL string) (id int64, created bool, err error) {
	key := FeedKey(feedURL)
	err = s.tx(func(tx *sql.Tx) error {
		e := tx.QueryRow(`SELECT id FROM shows WHERE feed_key = ?`, key).Scan(&id)
		if e == nil || !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		res, e := tx.Exec(`INSERT INTO shows (feed_key, feed_url_enc, feed_host, private, created_at) VALUES (?, ?, ?, ?, ?)`,
			key, s.seal(normalizeURL(feedURL)), hostOf(feedURL), b2i(looksPrivate(feedURL)), s.now())
		if e != nil {
			return e
		}
		created = true
		id, e = res.LastInsertId()
		return e
	})
	return
}

// ShowFetch is what the poller needs to fetch one feed.
type ShowFetch struct {
	ID           int64
	URL          string // decrypted: never log it, use Host
	Host         string
	Title        string
	ETag         string
	LastModified string
	ContentHash  string
	FailCount    int
	LastOKAt     int64
	FirstFetch   bool
	Private      bool // the URL carries a personal token
}

const showFetchCols = `id, feed_url_enc, feed_host, title, etag, last_modified, content_hash, fail_count, last_ok_at, private`

func (s *Store) scanShowFetch(row interface{ Scan(...any) error }) (ShowFetch, error) {
	var f ShowFetch
	var enc []byte
	if err := row.Scan(&f.ID, &enc, &f.Host, &f.Title, &f.ETag, &f.LastModified, &f.ContentHash, &f.FailCount, &f.LastOKAt, &f.Private); err != nil {
		return f, err
	}
	u, err := s.open(enc)
	f.URL = u
	f.FirstFetch = f.LastOKAt == 0
	return f, err
}

// ShowForFetch loads one show's fetch state.
func (s *Store) ShowForFetch(id int64) (ShowFetch, error) {
	f, err := s.scanShowFetch(s.db.QueryRow(`SELECT `+showFetchCols+` FROM shows WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	return f, err
}

// DueShows returns shows whose next fetch time has passed and that someone is
// subscribed to, oldest first.
func (s *Store) DueShows(limit int) ([]ShowFetch, error) {
	rows, err := s.db.Query(`SELECT `+showFetchCols+` FROM shows
		WHERE next_fetch_at <= ? AND EXISTS (SELECT 1 FROM subscriptions WHERE show_id = shows.id)
		ORDER BY next_fetch_at LIMIT ?`, s.now(), limit)
	if err != nil {
		return nil, err
	}
	var out []ShowFetch
	var broken []int64
	for rows.Next() {
		f, err := s.scanShowFetch(rows)
		if err != nil && f.ID != 0 {
			// A feed URL that will not decrypt (a changed master key, say)
			// must not stop every other show: skip it, and try it daily.
			broken = append(broken, f.ID)
			continue
		}
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, f)
	}
	err = rows.Err()
	rows.Close()
	for _, id := range broken {
		s.db.Exec(`UPDATE shows SET next_fetch_at = ?, last_error = 'the feed URL could not be decrypted' WHERE id = ?`, s.now()+24*3600*1000, id)
	}
	return out, err
}

// ShowIDsByPodpingKey finds the shows a Podping announcement refers to.
func (s *Store) ShowIDsByPodpingKey(key string) ([]int64, error) {
	rows, err := s.db.Query(`SELECT id FROM shows WHERE podping_key = ?`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// SetNextFetch schedules a show's next fetch (used by Podping to fetch now).
func (s *Store) SetNextFetch(id int64, at time.Time) error {
	_, err := s.db.Exec(`UPDATE shows SET next_fetch_at = ? WHERE id = ?`, at.UnixMilli(), id)
	return err
}

// FetchFailed records a failed fetch and when to try again.
func (s *Store) FetchFailed(id int64, msg string, next time.Time) error {
	_, err := s.db.Exec(`UPDATE shows SET fail_count = fail_count + 1, last_error = ?, last_fetch_at = ?, next_fetch_at = ? WHERE id = ?`,
		msg, s.now(), next.UnixMilli(), id)
	return err
}

// FetchUnchanged records a 304 (or an identical body).
func (s *Store) FetchUnchanged(id int64, next time.Time) error {
	now := s.now()
	_, err := s.db.Exec(`UPDATE shows SET fail_count = 0, last_error = '', last_fetch_at = ?, last_ok_at = ?, next_fetch_at = ? WHERE id = ?`,
		now, now, next.UnixMilli(), id)
	return err
}

// MoveFeed follows a permanent redirect to a new feed URL, unless another
// show already has that URL.
func (s *Store) MoveFeed(id int64, to string) error {
	_, err := s.db.Exec(`UPDATE OR IGNORE shows SET feed_key = ?, feed_url_enc = ?, feed_host = ?, private = max(private, ?) WHERE id = ?`,
		FeedKey(to), s.seal(normalizeURL(to)), hostOf(to), b2i(hasCredentials(to)), id)
	return err
}

// ShowUpdate is a parsed feed, ready to store.
type ShowUpdate struct {
	Title, Author, Description, Link, ImageURL, Language string
	PodcastGUID, Medium                                  string
	UsesPodping                                          bool
	PodpingKey                                           string // "" for private feeds
	Meta                                                 any    // stored as JSON
	ETag, LastModified, ContentHash                      string
	MovedTo                                              string // new feed URL after a permanent redirect
	Next                                                 time.Time
	Episodes                                             []EpisodeUpdate
}

// EpisodeUpdate is one parsed feed item.
type EpisodeUpdate struct {
	GUID, Title, Description, Link string
	PublishedAt                    time.Time
	Duration                       float64
	EnclosureURL, EnclosureType    string
	EnclosureLength                int64
	ImageURL                       string
	Season, Number                 int
	Kind                           string
	Meta                           any
	People                         []Person // podcast:person, the show's when the item has none
}

// Person is a host, guest or other credited person.
type Person struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	ImageURL string `json:"image_url,omitempty"`
	Href     string `json:"href,omitempty"`
}

// NameKey folds a person's name for matching across episodes and shows.
func NameKey(name string) string { return strings.Join(strings.Fields(strings.ToLower(name)), " ") }

func setPeopleTx(tx *sql.Tx, showID, episodeID int64, people []Person) error {
	if _, err := tx.Exec(`DELETE FROM episode_people WHERE episode_id = ?`, episodeID); err != nil {
		return err
	}
	for _, p := range people {
		key := NameKey(p.Name)
		if key == "" {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(p.Role))
		if role == "" {
			role = "host"
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO episode_people (episode_id, show_id, name_key, name, role, image_url, href)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, episodeID, showID, key, strings.TrimSpace(p.Name), role, p.ImageURL, p.Href); err != nil {
			return err
		}
	}
	return nil
}

// Delivered says which user received a new episode, and where it went.
type Delivered struct {
	UserID, EpisodeID int64
	State             string // inbox | queued
}

// FetchResult reports what a stored fetch changed.
type FetchResult struct {
	NewEpisodes []int64
	Delivered   []Delivered
}

// Never deliver more than this many episodes from one fetch: a feed that
// reissues its whole back catalogue with new GUIDs must not flood an Inbox.
const maxDeliverPerFetch = 5

// ApplyFetch stores a successful fetch: show metadata, new and changed
// episodes, and delivery of new episodes to subscribers' Inbox or Queue.
//
// Delivery rules: on a show's first fetch only subscribers who asked for it
// ("seed") get the single newest episode. Afterwards an episode is delivered
// when it is new to Phon and not older than a day before the newest episode
// already known, so back-catalogue additions stay quiet.
func (s *Store) ApplyFetch(showID int64, u ShowUpdate) (FetchResult, error) {
	var res FetchResult
	meta, err := json.Marshal(u.Meta)
	if err != nil {
		return res, err
	}
	now := s.now()
	err = s.tx(func(tx *sql.Tx) error {
		var lastOK, lastEpisode int64
		if err := tx.QueryRow(`SELECT last_ok_at, last_episode_at FROM shows WHERE id = ?`, showID).Scan(&lastOK, &lastEpisode); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		first := lastOK == 0

		type fresh struct {
			id        int64
			published int64
		}
		var added []fresh
		newest := lastEpisode
		for _, e := range u.Episodes {
			if e.GUID == "" {
				continue
			}
			em, err := json.Marshal(e.Meta)
			if err != nil {
				return err
			}
			kind := e.Kind
			if kind == "" {
				kind = "full"
			}
			pub := int64(0)
			if !e.PublishedAt.IsZero() {
				pub = e.PublishedAt.UnixMilli()
			}
			var enc []byte
			if e.EnclosureURL != "" {
				enc = s.seal(e.EnclosureURL)
			}
			var id int64
			var oldEnc []byte
			err = tx.QueryRow(`SELECT id, enclosure_url_enc FROM episodes WHERE show_id = ? AND guid = ?`, showID, e.GUID).Scan(&id, &oldEnc)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				r, err := tx.Exec(`INSERT INTO episodes (show_id, guid, title, description, link, published_at, duration,
					enclosure_url_enc, enclosure_type, enclosure_length, image_url, season, number, kind, meta, first_seen_at, updated_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					showID, e.GUID, e.Title, e.Description, e.Link, pub, e.Duration, enc, e.EnclosureType, e.EnclosureLength,
					e.ImageURL, e.Season, e.Number, kind, string(em), now, now)
				if err != nil {
					return err
				}
				id, _ = r.LastInsertId()
				added = append(added, fresh{id, pub})
				res.NewEpisodes = append(res.NewEpisodes, id)
				if err := setPeopleTx(tx, showID, id, e.People); err != nil {
					return err
				}
			case err != nil:
				return err
			default:
				// Keep the stored enclosure when it decrypts to the same URL, so the
				// row is not rewritten (and re-encrypted) on every poll.
				if old, _ := s.open(oldEnc); old == e.EnclosureURL {
					enc = oldEnc
				}
				r, err := tx.Exec(`UPDATE episodes SET title = ?, description = ?, link = ?, published_at = ?,
					duration = CASE WHEN ? > 0 THEN ? ELSE duration END,
					enclosure_url_enc = ?, enclosure_type = ?, enclosure_length = ?, image_url = ?, season = ?, number = ?,
					kind = ?, meta = ?, gone = 0, updated_at = ?
					WHERE id = ? AND (title != ? OR description != ? OR meta != ? OR published_at != ? OR image_url != ?
						OR enclosure_url_enc IS NOT ? OR gone = 1)`,
					e.Title, e.Description, e.Link, pub, e.Duration, e.Duration, enc, e.EnclosureType, e.EnclosureLength,
					e.ImageURL, e.Season, e.Number, kind, string(em), now,
					id, e.Title, e.Description, string(em), pub, e.ImageURL, enc)
				if err != nil {
					return err
				}
				if n, _ := r.RowsAffected(); n > 0 {
					if err := setPeopleTx(tx, showID, id, e.People); err != nil {
						return err
					}
				}
			}
			// A wrongly dated or scheduled item (year 2205) must not
			// become the delivery floor: nothing newer would be delivered.
			if pub > newest && pub <= now+24*3600*1000 {
				newest = pub
			}
		}

		// Which of the new episodes are delivered.
		var deliver []fresh
		if first {
			var best *fresh
			for i := range added {
				if best == nil || added[i].published > best.published {
					best = &added[i]
				}
			}
			if best != nil {
				deliver = []fresh{*best}
			}
		} else {
			floor := min(lastEpisode, now) - 24*3600*1000 // min: rows saved before the clamp above
			for _, a := range added {
				if a.published == 0 || a.published >= floor {
					deliver = append(deliver, a)
				}
			}
			// newest first, capped
			for i := 0; i < len(deliver); i++ {
				for j := i + 1; j < len(deliver); j++ {
					if deliver[j].published > deliver[i].published {
						deliver[i], deliver[j] = deliver[j], deliver[i]
					}
				}
			}
			if len(deliver) > maxDeliverPerFetch {
				deliver = deliver[:maxDeliverPerFetch]
			}
		}
		if len(deliver) > 0 {
			q := `SELECT user_id, sends_to_queue FROM subscriptions WHERE show_id = ?`
			if first {
				q += ` AND seed = 1`
			}
			rows, err := tx.Query(q, showID)
			if err != nil {
				return err
			}
			type sub struct {
				user    int64
				toQueue bool
			}
			var subs []sub
			for rows.Next() {
				var x sub
				if err := rows.Scan(&x.user, &x.toQueue); err != nil {
					rows.Close()
					return err
				}
				subs = append(subs, x)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			for _, x := range subs {
				// oldest first, so a batch lands in the Queue in publication order
				for i := len(deliver) - 1; i >= 0; i-- {
					state := "inbox"
					if x.toQueue {
						state = "queued"
					}
					if err := setStateTx(tx, x.user, deliver[i].id, state, 0, now); err != nil {
						return err
					}
					res.Delivered = append(res.Delivered, Delivered{x.user, deliver[i].id, state})
				}
			}
		}
		if first {
			if _, err := tx.Exec(`UPDATE subscriptions SET seed = 0 WHERE show_id = ?`, showID); err != nil {
				return err
			}
		}

		if u.MovedTo != "" {
			// A permanent redirect: follow it, unless another show already has that URL.
			if _, err := tx.Exec(`UPDATE OR IGNORE shows SET feed_key = ?, feed_url_enc = ?, feed_host = ?, private = max(private, ?) WHERE id = ?`,
				FeedKey(u.MovedTo), s.seal(normalizeURL(u.MovedTo)), hostOf(u.MovedTo), b2i(hasCredentials(u.MovedTo)), showID); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE shows SET title = ?, author = ?, description = ?, link = ?, image_url = ?, language = ?,
			podcast_guid = ?, medium = ?, uses_podping = ?, podping_key = CASE WHEN private = 1 THEN '' ELSE ? END, meta = ?,
			palette = CASE WHEN image_url = ? THEN palette ELSE '' END,
			etag = ?, last_modified = ?, content_hash = ?, last_fetch_at = ?, last_ok_at = ?, last_episode_at = ?,
			fail_count = 0, last_error = '', next_fetch_at = ? WHERE id = ?`,
			u.Title, u.Author, u.Description, u.Link, u.ImageURL, u.Language, u.PodcastGUID, u.Medium, b2i(u.UsesPodping),
			u.PodpingKey, string(meta), u.ImageURL, u.ETag, u.LastModified, u.ContentHash, now, now, newest, u.Next.UnixMilli(), showID)
		return err
	})
	return res, err
}

// EpisodeAudio is what the media pipeline needs to fetch an episode.
type EpisodeAudio struct {
	EpisodeID, ShowID int64
	URL               string // decrypted enclosure URL: never log it
	Type              string
	Length            int64
	Host              string
}

func (s *Store) EpisodeAudio(episodeID int64) (EpisodeAudio, error) {
	var a EpisodeAudio
	var enc []byte
	err := s.db.QueryRow(`SELECT id, show_id, enclosure_url_enc, enclosure_type, enclosure_length FROM episodes WHERE id = ?`, episodeID).
		Scan(&a.EpisodeID, &a.ShowID, &enc, &a.Type, &a.Length)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	a.URL, err = s.open(enc)
	a.Host = hostOf(a.URL)
	return a, err
}

// ShowsNeedingPalette lists shows with artwork but no extracted palette.
func (s *Store) ShowsNeedingPalette(limit int) (map[int64]string, error) {
	rows, err := s.db.Query(`SELECT id, image_url FROM shows WHERE palette = '' AND image_url != '' LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var u string
		if err := rows.Scan(&id, &u); err != nil {
			return nil, err
		}
		out[id] = u
	}
	return out, rows.Err()
}

// SetShowPalette stores a show's artwork palette (JSON), if its artwork is still imageURL.
func (s *Store) SetShowPalette(id int64, imageURL, paletteJSON string) error {
	_, err := s.db.Exec(`UPDATE shows SET palette = ? WHERE id = ? AND image_url = ?`, paletteJSON, id, imageURL)
	return err
}

// SetEpisodePalette stores an episode's own artwork palette (JSON).
func (s *Store) SetEpisodePalette(id int64, paletteJSON string) error {
	_, err := s.db.Exec(`UPDATE episodes SET palette = ? WHERE id = ?`, paletteJSON, id)
	return err
}

// Pace is what the poller needs to pace an unchanged show.
type Pace struct {
	LastEpisode time.Time
	UsesPodping bool
	GapDays     float64 // usual days between episodes, 0 when unknown
	Complete    bool
}

// ShowPace returns what the poller needs to pace an unchanged show.
func (s *Store) ShowPace(id int64) (Pace, error) {
	var p Pace
	var ms int64
	var meta string
	err := s.db.QueryRow(`SELECT last_episode_at, uses_podping, meta FROM shows WHERE id = ?`, id).Scan(&ms, &p.UsesPodping, &meta)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	if ms > 0 {
		p.LastEpisode = time.UnixMilli(ms)
	}
	rows, err := s.db.Query(`SELECT published_at FROM episodes WHERE show_id = ? AND gone = 0 AND published_at > 0 ORDER BY published_at DESC LIMIT 13`, id)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	var dates []int64
	for rows.Next() {
		var at int64
		if rows.Scan(&at) == nil {
			dates = append(dates, at)
		}
	}
	if f := frequencyOf(json.RawMessage(meta), dates); f != nil {
		p.GapDays, p.Complete = f.Days, f.Complete
	}
	return p, rows.Err()
}

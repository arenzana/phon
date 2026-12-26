// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
)

// Listening history (migration 0029, docs/api.md "Listening history and
// stats"): spans of continuous playback recorded by the players.

const (
	keepListenSpans = 400 * 24 * time.Hour // a calendar year plus January
	MaxListenBatch  = 500
	minListenS      = 5
	maxListenS      = 900
)

// ListenSpan is one stretch of continuous playback of one episode.
type ListenSpan struct {
	ID              string  `json:"id"`
	EpisodeID       int64   `json:"episode_id"`
	StartedAt       int64   `json:"started_at"`
	EndedAt         int64   `json:"ended_at"`
	TZOffsetMin     int     `json:"tz_offset_min"`
	FromS           float64 `json:"from_s"`
	ToS             float64 `json:"to_s"`
	ListenedS       float64 `json:"listened_s"`
	Speed           float64 `json:"speed"`
	SavedSilenceS   float64 `json:"saved_silence_s"`
	SavedSkipsS     float64 `json:"saved_skips_s"`
	SkippedChapters int     `json:"skipped_chapters"`
	Client          string  `json:"client"`
	Output          string  `json:"output,omitempty"`
	Finished        bool    `json:"finished"`
}

// ListenResult is what POST /api/listens answers.
type ListenResult struct {
	Stored    int  `json:"stored"`
	Duplicate int  `json:"duplicate"`
	Skipped   int  `json:"skipped"`
	History   bool `json:"history"`
}

var (
	listenClients = map[string]bool{"ios": true, "mac": true, "web": true, "carplay": true, "watch": true}
	listenOutputs = map[string]bool{"speaker": true, "headphones": true, "car": true, "airplay": true, "other": true}
)

func validSpanID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func finite(xs ...float64) bool {
	for _, x := range xs {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

// normalize applies defaults and reports whether the span may be stored.
func (sp *ListenSpan) normalize(now int64) bool {
	if sp.Speed == 0 {
		sp.Speed = 1
	}
	if !listenClients[sp.Client] {
		sp.Client = "other"
	}
	if sp.Output != "" && !listenOutputs[sp.Output] {
		sp.Output = "other"
	}
	switch {
	case !validSpanID(sp.ID), sp.EpisodeID <= 0,
		!finite(sp.FromS, sp.ToS, sp.ListenedS, sp.Speed, sp.SavedSilenceS, sp.SavedSkipsS),
		sp.StartedAt <= 0, sp.EndedAt < sp.StartedAt, sp.EndedAt > now+24*3600_000,
		sp.EndedAt < now-keepListenSpans.Milliseconds(),
		sp.TZOffsetMin < -840 || sp.TZOffsetMin > 840,
		sp.ListenedS < minListenS || sp.ListenedS > maxListenS,
		sp.ListenedS > float64(sp.EndedAt-sp.StartedAt)/1000+5,
		sp.Speed < 0.5 || sp.Speed > 4,
		sp.FromS < 0 || sp.ToS < sp.FromS,
		sp.SavedSilenceS < 0, sp.SavedSkipsS < 0 || sp.SavedSkipsS > 3600,
		sp.SkippedChapters < 0 || sp.SkippedChapters > 10000:
		return false
	}
	return true
}

// Day is the listener's own calendar date of the span's start.
func (sp ListenSpan) Day() string {
	return time.UnixMilli(sp.StartedAt).UTC().Add(time.Duration(sp.TZOffsetMin) * time.Minute).Format("2006-01-02")
}

// Saved is the wall-clock time the span saved: by speed, by Skip silences
// and by skipped chapters.
func (sp ListenSpan) Saved() (speed, silence, skips float64) {
	if sp.Speed > 1 {
		speed = sp.ListenedS * (sp.Speed - 1)
	}
	return speed, sp.SavedSilenceS / sp.Speed, sp.SavedSkipsS / sp.Speed
}

// ListeningHistoryOn reports the user's Listening history setting
// (settings.listening_history; missing means on).
func (s *Store) ListeningHistoryOn(userID int64) (bool, error) {
	var v sql.NullBool
	err := s.db.QueryRow(`SELECT `+userBool("settings", "listening_history")+` FROM users WHERE id = ?`, userID).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	return !v.Valid || v.Bool, nil
}

// AddListens stores a batch of spans, skipping duplicates and spans it
// cannot store, and adds each new one to the summaries.
func (s *Store) AddListens(userID int64, spans []ListenSpan) (ListenResult, error) {
	on, err := s.ListeningHistoryOn(userID)
	if err != nil {
		return ListenResult{}, err
	}
	if !on {
		return ListenResult{Skipped: len(spans)}, nil
	}
	res := ListenResult{History: true}
	now := s.now()
	err = s.tx(func(tx *sql.Tx) error {
		for _, sp := range spans {
			if !sp.normalize(now) {
				res.Skipped++
				continue
			}
			var showID int64
			err := tx.QueryRow(`SELECT e.show_id FROM episodes e
				LEFT JOIN user_episodes ue ON ue.episode_id = e.id AND ue.user_id = ?
				WHERE e.id = ?`+canSee, userID, sp.EpisodeID, userID).Scan(&showID)
			if errors.Is(err, sql.ErrNoRows) {
				res.Skipped++
				continue
			}
			if err != nil {
				return err
			}
			day := sp.Day()
			r, err := tx.Exec(`INSERT INTO listen_spans (user_id, id, episode_id, show_id, started_at, ended_at, tz_offset_min, day,
				from_s, to_s, listened_s, speed, saved_silence_s, saved_skips_s, skipped_chapters, client, output, finished, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (user_id, id) DO NOTHING`,
				userID, sp.ID, sp.EpisodeID, showID, sp.StartedAt, sp.EndedAt, sp.TZOffsetMin, day,
				sp.FromS, sp.ToS, sp.ListenedS, sp.Speed, sp.SavedSilenceS, sp.SavedSkipsS, sp.SkippedChapters, sp.Client, sp.Output, b2i(sp.Finished), now)
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n == 0 {
				res.Duplicate++
				continue
			}
			sSpeed, sSilence, sSkips := sp.Saved()
			if _, err := tx.Exec(`INSERT INTO listen_days (user_id, day, show_id, listened_s, speed_s, saved_speed_s, saved_silence_s, saved_skips_s, skipped_chapters, spans)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1)
				ON CONFLICT (user_id, day, show_id) DO UPDATE SET listened_s = listened_s + excluded.listened_s, speed_s = speed_s + excluded.speed_s,
				saved_speed_s = saved_speed_s + excluded.saved_speed_s, saved_silence_s = saved_silence_s + excluded.saved_silence_s,
				saved_skips_s = saved_skips_s + excluded.saved_skips_s, skipped_chapters = skipped_chapters + excluded.skipped_chapters, spans = spans + 1`,
				userID, day, showID, sp.ListenedS, sp.ListenedS*sp.Speed, sSpeed, sSilence, sSkips, sp.SkippedChapters); err != nil {
				return err
			}
			fin := ""
			if sp.Finished {
				fin = day
			}
			if _, err := tx.Exec(`INSERT INTO listen_episodes (user_id, episode_id, show_id, first_day, last_day, listened_s, finished_day)
				VALUES (?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (user_id, episode_id) DO UPDATE SET listened_s = listened_s + excluded.listened_s,
				first_day = min(first_day, excluded.first_day), last_day = max(last_day, excluded.last_day),
				finished_day = CASE WHEN excluded.finished_day = '' THEN finished_day
					WHEN finished_day = '' OR excluded.finished_day < finished_day THEN excluded.finished_day ELSE finished_day END`,
				userID, sp.EpisodeID, showID, day, day, sp.ListenedS, fin); err != nil {
				return err
			}
			res.Stored++
		}
		return nil
	})
	if err != nil {
		return ListenResult{}, err
	}
	return res, nil
}

// DeleteListens removes the user's whole listening history.
func (s *Store) DeleteListens(userID int64) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, q := range []string{`DELETE FROM listen_spans WHERE user_id = ?`, `DELETE FROM listen_days WHERE user_id = ?`, `DELETE FROM listen_episodes WHERE user_id = ?`} {
			if _, err := tx.Exec(q, userID); err != nil {
				return err
			}
		}
		_, err := bumpSeq(tx, userID)
		return err
	})
}

// ListenSpans is the user's raw spans, oldest first (for the export).
func (s *Store) ListenSpans(userID int64) ([]ListenSpan, error) {
	rows, err := s.db.Query(`SELECT id, episode_id, started_at, ended_at, tz_offset_min, from_s, to_s, listened_s, speed,
		saved_silence_s, saved_skips_s, skipped_chapters, client, output, finished
		FROM listen_spans WHERE user_id = ? ORDER BY started_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ListenSpan{}
	for rows.Next() {
		var sp ListenSpan
		if err := rows.Scan(&sp.ID, &sp.EpisodeID, &sp.StartedAt, &sp.EndedAt, &sp.TZOffsetMin, &sp.FromS, &sp.ToS, &sp.ListenedS, &sp.Speed,
			&sp.SavedSilenceS, &sp.SavedSkipsS, &sp.SkippedChapters, &sp.Client, &sp.Output, &sp.Finished); err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// ListenDay is one daily summary row (for the export).
type ListenDay struct {
	Date            string  `json:"date"`
	ShowID          int64   `json:"show_id"`
	ListenedS       float64 `json:"listened_s"`
	SavedSpeedS     float64 `json:"saved_speed_s"`
	SavedSilenceS   float64 `json:"saved_silence_s"`
	SavedSkipsS     float64 `json:"saved_skips_s"`
	SkippedChapters int     `json:"skipped_chapters"`
	Spans           int     `json:"spans"`
}

// ListenDays is every daily summary of the user, oldest first.
func (s *Store) ListenDays(userID int64) ([]ListenDay, error) {
	rows, err := s.db.Query(`SELECT day, show_id, listened_s, saved_speed_s, saved_silence_s, saved_skips_s, skipped_chapters, spans
		FROM listen_days WHERE user_id = ? ORDER BY day, show_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ListenDay{}
	for rows.Next() {
		var d ListenDay
		if err := rows.Scan(&d.Date, &d.ShowID, &d.ListenedS, &d.SavedSpeedS, &d.SavedSilenceS, &d.SavedSkipsS, &d.SkippedChapters, &d.Spans); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ---- stats ----

// Stats is GET /api/stats.
type Stats struct {
	Range             string      `json:"range"`
	From              string      `json:"from"`
	To                string      `json:"to"`
	Today             string      `json:"today"`
	History           bool        `json:"history"`
	FirstDay          string      `json:"first_day"`
	Days              int         `json:"days"`
	DaysListened      int         `json:"days_listened"`
	ListenedS         int64       `json:"listened_s"`
	PerDayS           int64       `json:"per_day_s"`
	PreviousListenedS int64       `json:"previous_listened_s"`
	Saved             StatsSaved  `json:"saved"`
	AverageSpeed      float64     `json:"average_speed"`
	Finished          int         `json:"finished"`
	Started           int         `json:"started"`
	Shows             int         `json:"shows"`
	ShowsNew          int         `json:"shows_new"`
	Streak            StatsStreak `json:"streak"`
	BusiestDay        *StatsDay   `json:"busiest_day"`
	TopShows          []StatsShow `json:"top_shows"`
	Bars              StatsBars   `json:"bars"`
	Calendar          StatsCal    `json:"calendar"`
}

type StatsSaved struct {
	TotalS          int64 `json:"total_s"`
	SpeedS          int64 `json:"speed_s"`
	SilenceS        int64 `json:"silence_s"`
	SkipsS          int64 `json:"skips_s"`
	SkippedChapters int64 `json:"skipped_chapters"`
}

type StatsStreak struct {
	Current     int    `json:"current"`
	CurrentFrom string `json:"current_from"`
	Longest     int    `json:"longest"`
	LongestFrom string `json:"longest_from"`
}

type StatsDay struct {
	Date      string `json:"date"`
	ListenedS int64  `json:"listened_s"`
}

type StatsShow struct {
	ShowID    int64  `json:"show_id"`
	Title     string `json:"title"`
	ListenedS int64  `json:"listened_s"`
	Finished  int    `json:"finished"`
}

type StatsBar struct {
	Key       string `json:"key"`
	ListenedS int64  `json:"listened_s"`
}

type StatsBars struct {
	Unit  string     `json:"unit"`
	Items []StatsBar `json:"items"`
}

type StatsCal struct {
	Year int        `json:"year"`
	Days []StatsDay `json:"days"`
}

// ErrBadStatsQuery is an unknown range or a date that is not YYYY-MM-DD.
var ErrBadStatsQuery = errors.New("range must be week, month, year or all, and date YYYY-MM-DD")

const dayFmt = "2006-01-02"

func parseDay(s string) (time.Time, error) { return time.Parse(dayFmt, s) }

// statsToday is today for the user when the device did not say: the local
// date in the offset of their latest span, else UTC.
func (s *Store) statsToday(userID int64) string {
	var off int
	_ = s.db.QueryRow(`SELECT tz_offset_min FROM listen_spans WHERE user_id = ? ORDER BY ended_at DESC LIMIT 1`, userID).Scan(&off)
	return time.UnixMilli(s.now()).UTC().Add(time.Duration(off) * time.Minute).Format(dayFmt)
}

// rangeOf is the period of kind rng containing d (week starts on Monday).
func rangeOf(rng string, d time.Time) (from, to time.Time) {
	switch rng {
	case "week":
		from = d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
		return from, from.AddDate(0, 0, 6)
	case "month":
		from = time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC)
		return from, from.AddDate(0, 1, -1)
	default:
		from = time.Date(d.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
		return from, from.AddDate(1, 0, -1)
	}
}

func r0(x float64) int64 { return int64(math.Round(x)) }

// Stats computes the Profile and Stats numbers from the summaries.
func (s *Store) Stats(userID int64, rng, date string) (Stats, error) {
	if rng == "" {
		rng = "year"
	}
	if rng != "week" && rng != "month" && rng != "year" && rng != "all" {
		return Stats{}, ErrBadStatsQuery
	}
	if date == "" {
		date = s.statsToday(userID)
	}
	today, err := parseDay(date)
	if err != nil {
		return Stats{}, ErrBadStatsQuery
	}
	on, err := s.ListeningHistoryOn(userID)
	if err != nil {
		return Stats{}, err
	}
	st := Stats{Range: rng, Today: date, History: on, TopShows: []StatsShow{}}
	var first sql.NullString
	if err := s.db.QueryRow(`SELECT min(day) FROM listen_days WHERE user_id = ?`, userID).Scan(&first); err != nil {
		return Stats{}, err
	}
	st.FirstDay = first.String

	var from, to, pFrom, pTo time.Time
	if rng == "all" {
		from, to = today, today
		if f, err := parseDay(st.FirstDay); err == nil && f.Before(today) {
			from = f
		}
	} else {
		from, to = rangeOf(rng, today)
		pFrom, pTo = rangeOf(rng, from.AddDate(0, 0, -1))
	}
	st.From, st.To = from.Format(dayFmt), to.Format(dayFmt)
	last := to
	if today.Before(last) {
		last = today
	}
	if !last.Before(from) {
		st.Days = int(last.Sub(from).Hours()/24) + 1
	}
	if rng == "all" && st.FirstDay == "" {
		st.Days = 0
	}

	var listened, speedS, sSpeed, sSilence, sSkips sql.NullFloat64
	var chapters sql.NullInt64
	if err := s.db.QueryRow(`SELECT sum(listened_s), sum(speed_s), sum(saved_speed_s), sum(saved_silence_s), sum(saved_skips_s), sum(skipped_chapters),
		count(DISTINCT day), count(DISTINCT show_id)
		FROM listen_days WHERE user_id = ? AND day BETWEEN ? AND ?`, userID, st.From, st.To).
		Scan(&listened, &speedS, &sSpeed, &sSilence, &sSkips, &chapters, &st.DaysListened, &st.Shows); err != nil {
		return Stats{}, err
	}
	st.ListenedS = r0(listened.Float64)
	if st.Days > 0 {
		st.PerDayS = r0(listened.Float64 / float64(st.Days))
	}
	st.Saved = StatsSaved{SpeedS: r0(sSpeed.Float64), SilenceS: r0(sSilence.Float64), SkipsS: r0(sSkips.Float64), SkippedChapters: chapters.Int64}
	st.Saved.TotalS = st.Saved.SpeedS + st.Saved.SilenceS + st.Saved.SkipsS
	st.AverageSpeed = 1
	if listened.Float64 > 0 {
		st.AverageSpeed = math.Round(speedS.Float64/listened.Float64*100) / 100
	}
	if rng != "all" {
		var prev sql.NullFloat64
		if err := s.db.QueryRow(`SELECT sum(listened_s) FROM listen_days WHERE user_id = ? AND day BETWEEN ? AND ?`,
			userID, pFrom.Format(dayFmt), pTo.Format(dayFmt)).Scan(&prev); err != nil {
			return Stats{}, err
		}
		st.PreviousListenedS = r0(prev.Float64)
	}
	if err := s.db.QueryRow(`SELECT
		(SELECT count(*) FROM listen_episodes WHERE user_id = ?1 AND finished_day BETWEEN ?2 AND ?3),
		(SELECT count(*) FROM listen_episodes WHERE user_id = ?1 AND first_day BETWEEN ?2 AND ?3),
		(SELECT count(*) FROM (SELECT min(day) d FROM listen_days WHERE user_id = ?1 GROUP BY show_id) WHERE d BETWEEN ?2 AND ?3)`,
		userID, st.From, st.To).Scan(&st.Finished, &st.Started, &st.ShowsNew); err != nil {
		return Stats{}, err
	}

	// Busiest day and the per-day series (bars for week/month, calendar).
	daily, err := s.dailyTotals(userID, st.From, st.To)
	if err != nil {
		return Stats{}, err
	}
	for _, d := range daily {
		if st.BusiestDay == nil || d.ListenedS > st.BusiestDay.ListenedS {
			d := d
			st.BusiestDay = &d
		}
	}

	if err := s.topShows(&st, userID); err != nil {
		return Stats{}, err
	}
	st.Bars = bars(rng, from, to, daily)

	calFrom, calTo := rangeOf("year", today)
	st.Calendar.Year = today.Year()
	if st.Calendar.Days, err = s.dailyTotals(userID, calFrom.Format(dayFmt), calTo.Format(dayFmt)); err != nil {
		return Stats{}, err
	}
	if st.Streak, err = s.streak(userID, today); err != nil {
		return Stats{}, err
	}
	return st, nil
}

func (s *Store) dailyTotals(userID int64, from, to string) ([]StatsDay, error) {
	rows, err := s.db.Query(`SELECT day, sum(listened_s) FROM listen_days WHERE user_id = ? AND day BETWEEN ? AND ?
		GROUP BY day HAVING sum(listened_s) > 0 ORDER BY day`, userID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatsDay{}
	for rows.Next() {
		var d StatsDay
		var v float64
		if err := rows.Scan(&d.Date, &v); err != nil {
			return nil, err
		}
		d.ListenedS = r0(v)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) topShows(st *Stats, userID int64) error {
	rows, err := s.db.Query(`SELECT d.show_id, coalesce(sh.title, ''), sum(d.listened_s),
		(SELECT count(*) FROM listen_episodes le WHERE le.user_id = d.user_id AND le.show_id = d.show_id AND le.finished_day BETWEEN ?2 AND ?3)
		FROM listen_days d LEFT JOIN shows sh ON sh.id = d.show_id
		WHERE d.user_id = ?1 AND d.day BETWEEN ?2 AND ?3
		GROUP BY d.show_id ORDER BY sum(d.listened_s) DESC, d.show_id LIMIT 10`, userID, st.From, st.To)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sh StatsShow
		var v float64
		if err := rows.Scan(&sh.ShowID, &sh.Title, &v, &sh.Finished); err != nil {
			return err
		}
		sh.ListenedS = r0(v)
		st.TopShows = append(st.TopShows, sh)
	}
	return rows.Err()
}

// bars buckets the daily totals for the chart: days for a week or month,
// months for a year, calendar years for all. Every bucket is present.
func bars(rng string, from, to time.Time, daily []StatsDay) StatsBars {
	sum := map[string]int64{}
	var keyLen int
	var b StatsBars
	switch rng {
	case "week", "month":
		b.Unit, keyLen = "day", 10
		for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
			b.Items = append(b.Items, StatsBar{Key: d.Format(dayFmt)})
		}
	case "year":
		b.Unit, keyLen = "month", 7
		for m := 1; m <= 12; m++ {
			b.Items = append(b.Items, StatsBar{Key: fmt.Sprintf("%04d-%02d", from.Year(), m)})
		}
	default:
		b.Unit, keyLen = "year", 4
		for y := from.Year(); y <= to.Year(); y++ {
			b.Items = append(b.Items, StatsBar{Key: fmt.Sprintf("%04d", y)})
		}
	}
	for _, d := range daily {
		sum[d.Date[:keyLen]] += d.ListenedS
	}
	for i := range b.Items {
		b.Items[i].ListenedS = sum[b.Items[i].Key]
	}
	return b
}

// streak: days in a row with listening. The current streak counts back from
// today, or from yesterday when today has nothing yet.
func (s *Store) streak(userID int64, today time.Time) (StatsStreak, error) {
	rows, err := s.db.Query(`SELECT DISTINCT day FROM listen_days WHERE user_id = ? AND listened_s > 0 ORDER BY day`, userID)
	if err != nil {
		return StatsStreak{}, err
	}
	defer rows.Close()
	var days []time.Time
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return StatsStreak{}, err
		}
		if t, err := parseDay(d); err == nil && !t.After(today) {
			days = append(days, t)
		}
	}
	if err := rows.Err(); err != nil {
		return StatsStreak{}, err
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	var st StatsStreak
	runStart, runLen := time.Time{}, 0
	for i, d := range days {
		if i > 0 && d.Sub(days[i-1]) == 24*time.Hour {
			runLen++
		} else {
			runStart, runLen = d, 1
		}
		if runLen > st.Longest {
			st.Longest, st.LongestFrom = runLen, runStart.Format(dayFmt)
		}
	}
	if n := len(days); n > 0 {
		lastDay := days[n-1]
		if lastDay.Equal(today) || lastDay.Equal(today.AddDate(0, 0, -1)) {
			st.Current, st.CurrentFrom = runLen, runStart.Format(dayFmt)
		}
	}
	return st, nil
}

// ExportEpisode is one episode with state for the user (for the export).
type ExportEpisode struct {
	EpisodeID  int64   `json:"episode_id"`
	ShowID     int64   `json:"show_id"`
	GUID       string  `json:"guid"`
	Title      string  `json:"title"`
	State      string  `json:"state"`
	Position   float64 `json:"position"`
	PositionAt int64   `json:"position_at"`
	PlayedAt   int64   `json:"played_at"`
	QueueOrder float64 `json:"queue_order"`
}

// ExportEpisodes is every episode the user has state on.
func (s *Store) ExportEpisodes(userID int64) ([]ExportEpisode, error) {
	rows, err := s.db.Query(`SELECT e.id, e.show_id, e.guid, e.title, ue.state, ue.position, ue.position_at, ue.played_at, ue.queue_pos
		FROM user_episodes ue JOIN episodes e ON e.id = ue.episode_id WHERE ue.user_id = ? ORDER BY e.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExportEpisode{}
	for rows.Next() {
		var e ExportEpisode
		if err := rows.Scan(&e.EpisodeID, &e.ShowID, &e.GUID, &e.Title, &e.State, &e.Position, &e.PositionAt, &e.PlayedAt, &e.QueueOrder); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

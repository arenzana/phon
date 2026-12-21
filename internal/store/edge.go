// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Edge AI (design notes "Edge AI"): registered Apple devices transcribe episodes
// for the server and upload the result.

// ErrConflict: someone else holds it (an edge job leased by another device).
var ErrConflict = errors.New("conflict")

// EdgeEngine is one thing a device can run.
type EdgeEngine struct {
	Job       string   `json:"job"` // transcript | chapters | sponsors
	Engine    string   `json:"engine"`
	Version   string   `json:"version"`
	Languages []string `json:"languages,omitempty"`
	XRealtime float64  `json:"x_realtime,omitempty"`
	Context   int      `json:"context,omitempty"`
}

// EdgeDevice is a native install's registered capabilities.
type EdgeDevice struct {
	Device            string       `json:"device"`
	UserID            int64        `json:"-"`
	Class             string       `json:"class"`
	Model             string       `json:"model"`
	OS                string       `json:"os"`
	AppBuild          int          `json:"app_build"`
	ChargingOnly      bool         `json:"charging_only"`
	AppleIntelligence bool         `json:"apple_intelligence"`
	UseForAnalysis    bool         `json:"use_for_analysis"`
	Engines           []EdgeEngine `json:"engines"`
	LastSeen          int64        `json:"last_seen"`
}

// EdgeJob is a job offered to devices.
type EdgeJob struct {
	ID           int64   `json:"id"`
	EpisodeID    int64   `json:"episode_id"`
	Kind         string  `json:"job"`
	Status       string  `json:"status"` // open | done | fallback
	AudioETag    string  `json:"-"`
	Language     string  `json:"language"`
	CreatedAt    int64   `json:"created_at"`
	DeadlineAt   int64   `json:"deadline_at"`
	Lease        string  `json:"-"`
	LeaseDevice  string  `json:"-"`
	LeaseExpires int64   `json:"-"`
	Engine       string  `json:"engine,omitempty"`
	Version      string  `json:"version,omitempty"`
	DeviceClass  string  `json:"device_class,omitempty"`
	WallSeconds  float64 `json:"wall_seconds,omitempty"`
	AudioSeconds float64 `json:"audio_seconds,omitempty"`
	DoneAt       int64   `json:"done_at,omitempty"`
	Reason       string  `json:"reason,omitempty"`
}

// EdgeRule is an allow-list entry for edge results.
type EdgeRule struct {
	Kind     string `json:"job"`
	Engine   string `json:"engine"`
	Version  string `json:"version"` // prefix
	Status   string `json:"status"`  // accepted | suspended | off
	Checks   int    `json:"checks"`
	Fails    int    `json:"fails"`
	Accepted int    `json:"accepted"`
	Note     string `json:"note,omitempty"`
}

// A device not seen for this long gets no offers.
const edgeStale = 14 * 24 * time.Hour

const edgeEnabledKey = "edge:enabled"

// EdgeEnabled is the server-wide switch (on unless an admin turned it off).
func (s *Store) EdgeEnabled() bool {
	v, _ := s.GetKV(edgeEnabledKey)
	return v != "off"
}

func (s *Store) SetEdgeEnabled(on bool) error {
	v := "on"
	if !on {
		v = "off"
	}
	return s.SetKV(edgeEnabledKey, v)
}

// UserEdgeOn is the user's "Use my devices for analysis" (settings
// use_device_analysis, on unless set to false).
func (s *Store) UserEdgeOn(userID int64) bool {
	var raw string
	if err := s.db.QueryRow(`SELECT settings FROM users WHERE id = ?`, userID).Scan(&raw); err != nil {
		return false
	}
	var st struct {
		Use *bool `json:"use_device_analysis"`
	}
	json.Unmarshal([]byte(raw), &st)
	return st.Use == nil || *st.Use
}

// PutEdgeDevice stores a device's capabilities for a user (a device that
// moves to another account moves with it).
func (s *Store) PutEdgeDevice(userID int64, d EdgeDevice) error {
	if d.Device == "" || len(d.Device) > 64 {
		return errors.New("device must be an id of at most 64 characters")
	}
	if len(d.Engines) > 32 {
		return errors.New("too many engines")
	}
	if d.Engines == nil {
		d.Engines = []EdgeEngine{}
	}
	eng, _ := json.Marshal(d.Engines)
	_, err := s.db.Exec(`INSERT INTO edge_devices (device, user_id, class, model, os, app_build, charging_only, apple_intelligence, use_for_analysis, engines, last_seen)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(device) DO UPDATE SET user_id = excluded.user_id, class = excluded.class, model = excluded.model, os = excluded.os,
			app_build = excluded.app_build, charging_only = excluded.charging_only, apple_intelligence = excluded.apple_intelligence,
			use_for_analysis = excluded.use_for_analysis, engines = excluded.engines, last_seen = excluded.last_seen`,
		d.Device, userID, trunc(d.Class, 16), trunc(d.Model, 40), trunc(d.OS, 20), d.AppBuild, b2i(d.ChargingOnly), b2i(d.AppleIntelligence),
		b2i(d.UseForAnalysis), string(eng), s.now())
	return err
}

func trunc(v string, n int) string {
	if len(v) > n {
		return strings.ToValidUTF8(v[:n], "") // never half a character
	}
	return v
}

// DeleteEdgeDevice forgets one of the user's devices.
func (s *Store) DeleteEdgeDevice(userID int64, device string) error {
	_, err := s.db.Exec(`DELETE FROM edge_devices WHERE user_id = ? AND device = ?`, userID, device)
	return err
}

const edgeDeviceCols = `device, user_id, class, model, os, app_build, charging_only, apple_intelligence, use_for_analysis, engines, last_seen`

func scanEdgeDevice(row interface{ Scan(...any) error }) (EdgeDevice, error) {
	var d EdgeDevice
	var eng string
	err := row.Scan(&d.Device, &d.UserID, &d.Class, &d.Model, &d.OS, &d.AppBuild, &d.ChargingOnly, &d.AppleIntelligence, &d.UseForAnalysis, &eng, &d.LastSeen)
	json.Unmarshal([]byte(eng), &d.Engines)
	return d, err
}

func (s *Store) edgeDevices(where string, args ...any) ([]EdgeDevice, error) {
	rows, err := s.db.Query(`SELECT `+edgeDeviceCols+` FROM edge_devices WHERE `+where+` ORDER BY last_seen DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EdgeDevice{}
	for rows.Next() {
		d, err := scanEdgeDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// EdgeDevices lists a user's registered devices.
func (s *Store) EdgeDevices(userID int64) ([]EdgeDevice, error) {
	return s.edgeDevices(`user_id = ?`, userID)
}

func (s *Store) edgeDevice(device string) (EdgeDevice, error) {
	d, err := scanEdgeDevice(s.db.QueryRow(`SELECT `+edgeDeviceCols+` FROM edge_devices WHERE device = ?`, device))
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// EdgeRules lists the allow-list.
func (s *Store) EdgeRules() ([]EdgeRule, error) {
	rows, err := s.db.Query(`SELECT kind, engine, version, status, checks, fails, accepted, note FROM edge_engines ORDER BY kind, engine, version`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EdgeRule{}
	for rows.Next() {
		var r EdgeRule
		if err := rows.Scan(&r.Kind, &r.Engine, &r.Version, &r.Status, &r.Checks, &r.Fails, &r.Accepted, &r.Note); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetEdgeRule adds or changes an allow-list entry. Turning a suspended one
// back on clears its failures.
func (s *Store) SetEdgeRule(kind, engine, version, status string) error {
	switch status {
	case "accepted", "suspended", "off":
	default:
		return errors.New("status is accepted, suspended or off")
	}
	if kind != "transcript" && kind != "chapters" && kind != "sponsors" {
		return errors.New("job is transcript, chapters or sponsors")
	}
	if engine == "" || version == "" {
		return errors.New("engine and version are required")
	}
	_, err := s.db.Exec(`INSERT INTO edge_engines (kind, engine, version, status) VALUES (?, ?, ?, ?)
		ON CONFLICT(kind, engine, version) DO UPDATE SET status = excluded.status,
			fails = CASE WHEN excluded.status = 'accepted' THEN 0 ELSE fails END`, kind, engine, version, status)
	return err
}

// EdgeRule finds the entry that covers an engine version: the longest
// matching version prefix.
func (s *Store) EdgeRule(kind, engine, version string) (EdgeRule, bool) {
	rules, err := s.EdgeRules()
	if err != nil {
		return EdgeRule{}, false
	}
	var best EdgeRule
	found := false
	for _, r := range rules {
		if r.Kind != kind || r.Engine != engine {
			continue
		}
		if version == r.Version || strings.HasPrefix(version, r.Version+".") {
			if !found || len(r.Version) > len(best.Version) {
				best, found = r, true
			}
		}
	}
	return best, found
}

// EdgeAccepts reports whether results from this engine version are accepted now.
func (s *Store) EdgeAccepts(kind, engine, version string) bool {
	r, ok := s.EdgeRule(kind, engine, version)
	return ok && r.Status == "accepted"
}

// EdgeAccepted counts an accepted result for an engine version and returns
// how many there have been, for the spot-check schedule.
func (s *Store) EdgeAccepted(kind, engine, version string) int {
	r, ok := s.EdgeRule(kind, engine, version)
	if !ok {
		return 0
	}
	s.db.Exec(`UPDATE edge_engines SET accepted = accepted + 1 WHERE kind = ? AND engine = ? AND version = ?`, r.Kind, r.Engine, r.Version)
	return r.Accepted + 1
}

// EdgeSpotCheck records a spot check. Three failures in a row suspend the
// engine version; it reports whether that happened.
func (s *Store) EdgeSpotCheck(kind, engine, version string, pass bool) (suspended bool) {
	r, ok := s.EdgeRule(kind, engine, version)
	if !ok {
		return false
	}
	if pass {
		s.db.Exec(`UPDATE edge_engines SET checks = checks + 1, fails = 0 WHERE kind = ? AND engine = ? AND version = ?`, r.Kind, r.Engine, r.Version)
		return false
	}
	s.db.Exec(`UPDATE edge_engines SET checks = checks + 1, fails = fails + 1,
		status = CASE WHEN fails + 1 >= 3 AND status = 'accepted' THEN 'suspended' ELSE status END
		WHERE kind = ? AND engine = ? AND version = ?`, r.Kind, r.Engine, r.Version)
	return r.Fails+1 >= 3 && r.Status == "accepted"
}

// deviceRuns reports whether a device has an accepted engine for a job and
// language (ISO 639-1; empty languages means any).
func (s *Store) deviceRuns(d EdgeDevice, kind, language string) (EdgeEngine, bool) {
	for _, e := range d.Engines {
		if e.Job != kind || !s.EdgeAccepts(kind, e.Engine, e.Version) {
			continue
		}
		if language == "" || len(e.Languages) == 0 {
			return e, true
		}
		for _, l := range e.Languages {
			if strings.EqualFold(l, language) || strings.HasPrefix(strings.ToLower(l), strings.ToLower(language)+"-") {
				return e, true
			}
		}
	}
	return EdgeEngine{}, false
}

// EligibleEdgeDevices lists devices that may take a job for an episode: the
// devices of people subscribed to its show (a private feed has only its own
// subscriber) who are the admin, covered or trusted, have analysis on, seen in the last two weeks, with an
// accepted engine for the job and language. Empty when the server switch is off.
func (s *Store) EligibleEdgeDevices(episodeID int64, kind, language string) ([]EdgeDevice, error) {
	if !s.EdgeEnabled() {
		return nil, nil
	}
	devs, err := s.edgeDevices(`use_for_analysis = 1 AND last_seen >= ? AND user_id IN
		(SELECT sub.user_id FROM subscriptions sub JOIN episodes e ON e.show_id = sub.show_id WHERE e.id = ?)`,
		s.Now().Add(-edgeStale).UnixMilli(), episodeID)
	if err != nil {
		return nil, err
	}
	out := devs[:0]
	for _, d := range devs {
		// Only a trusted user's device gets offers: anyone else's result
		// would apply to them only, and the server would still need its own.
		if _, ok := s.deviceRuns(d, kind, language); ok && s.UserEdgeOn(d.UserID) && s.UserAIFlags(d.UserID).Trusted {
			out = append(out, d)
		}
	}
	return out, nil
}

const edgeJobCols = `id, episode_id, kind, status, audio_etag, language, created_at, deadline_at, lease, lease_device, lease_expires,
	engine, version, device_class, wall_seconds, audio_seconds, done_at, reason`

func scanEdgeJob(row interface{ Scan(...any) error }) (EdgeJob, error) {
	var j EdgeJob
	err := row.Scan(&j.ID, &j.EpisodeID, &j.Kind, &j.Status, &j.AudioETag, &j.Language, &j.CreatedAt, &j.DeadlineAt, &j.Lease, &j.LeaseDevice,
		&j.LeaseExpires, &j.Engine, &j.Version, &j.DeviceClass, &j.WallSeconds, &j.AudioSeconds, &j.DoneAt, &j.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	return j, err
}

func (s *Store) edgeJobs(where string, args ...any) ([]EdgeJob, error) {
	rows, err := s.db.Query(`SELECT `+edgeJobCols+` FROM edge_jobs WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EdgeJob
	for rows.Next() {
		j, err := scanEdgeJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// EdgeJob returns one job.
func (s *Store) EdgeJob(id int64) (EdgeJob, error) {
	return scanEdgeJob(s.db.QueryRow(`SELECT `+edgeJobCols+` FROM edge_jobs WHERE id = ?`, id))
}

// LatestEdgeJob is the newest job for an episode and kind, any status.
func (s *Store) LatestEdgeJob(episodeID int64, kind string) (EdgeJob, error) {
	return scanEdgeJob(s.db.QueryRow(`SELECT `+edgeJobCols+` FROM edge_jobs WHERE episode_id = ? AND kind = ? ORDER BY id DESC LIMIT 1`, episodeID, kind))
}

// CreateEdgeJob opens a job for an episode's current copy; an open one is
// returned as it is (created false).
func (s *Store) CreateEdgeJob(episodeID int64, kind, etag, language string, deadline time.Time) (EdgeJob, bool, error) {
	if j, err := scanEdgeJob(s.db.QueryRow(`SELECT `+edgeJobCols+` FROM edge_jobs WHERE episode_id = ? AND kind = ? AND status = 'open'`, episodeID, kind)); err == nil {
		return j, false, nil
	}
	res, err := s.db.Exec(`INSERT INTO edge_jobs (episode_id, kind, audio_etag, language, created_at, deadline_at) VALUES (?, ?, ?, ?, ?, ?)`,
		episodeID, kind, etag, language, s.now(), deadline.UnixMilli())
	if err != nil {
		// Two callers raced to open the same job (edge_jobs_open is unique):
		// the other one won, so use its job.
		if j, e := scanEdgeJob(s.db.QueryRow(`SELECT `+edgeJobCols+` FROM edge_jobs WHERE episode_id = ? AND kind = ? AND status = 'open'`, episodeID, kind)); e == nil {
			return j, false, nil
		}
		return EdgeJob{}, false, err
	}
	id, _ := res.LastInsertId()
	j, err := s.EdgeJob(id)
	return j, true, err
}

// ExpediteEdgeJob moves an open job's deadline to now (someone pressed play).
func (s *Store) ExpediteEdgeJob(episodeID int64, kind string) (bool, error) {
	res, err := s.db.Exec(`UPDATE edge_jobs SET deadline_at = min(deadline_at, ?) WHERE episode_id = ? AND kind = ? AND status = 'open'`, s.now(), episodeID, kind)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// EdgeOffers lists open jobs a device may lease now: before their deadline,
// not leased by another device, for episodes of shows its user subscribes
// to, with an accepted engine on the device. Only the admin's, a covered
// or a trusted user's devices get offers.
func (s *Store) EdgeOffers(userID int64, device string) ([]EdgeJob, error) {
	d, err := s.edgeDevice(device)
	if errors.Is(err, ErrNotFound) || (err == nil && d.UserID != userID) {
		return []EdgeJob{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !s.EdgeEnabled() || !s.UserEdgeOn(userID) || !d.UseForAnalysis || !s.UserAIFlags(userID).Trusted {
		return []EdgeJob{}, nil
	}
	now := s.now()
	jobs, err := s.edgeJobs(`status = 'open' AND deadline_at > ? AND (lease = '' OR lease_expires <= ? OR lease_device = ?)
		AND episode_id IN (SELECT e.id FROM episodes e JOIN subscriptions sub ON sub.show_id = e.show_id WHERE sub.user_id = ?)`,
		now, now, device, userID)
	if err != nil {
		return nil, err
	}
	out := []EdgeJob{}
	for _, j := range jobs {
		if _, ok := s.deviceRuns(d, j.Kind, j.Language); ok {
			out = append(out, j)
		}
	}
	return out, nil
}

// LeaseEdgeJob gives a job to a device for ttl. ErrConflict when another
// device holds an unexpired lease, ErrNotFound when the job is not on offer
// to this device (done, past its deadline, or not its user's show).
func (s *Store) LeaseEdgeJob(id, userID int64, device string, ttl time.Duration) (EdgeJob, EdgeEngine, error) {
	offers, err := s.EdgeOffers(userID, device)
	if err != nil {
		return EdgeJob{}, EdgeEngine{}, err
	}
	var job *EdgeJob
	for i := range offers {
		if offers[i].ID == id {
			job = &offers[i]
		}
	}
	if job == nil {
		if j, err := s.EdgeJob(id); err == nil && j.Status == "open" && j.Lease != "" && j.LeaseExpires > s.now() && j.LeaseDevice != device &&
			s.subscribedTo(userID, j.EpisodeID) {
			return EdgeJob{}, EdgeEngine{}, ErrConflict
		}
		return EdgeJob{}, EdgeEngine{}, ErrNotFound
	}
	b := make([]byte, 16)
	rand.Read(b)
	token := hex.EncodeToString(b)
	now := s.now()
	res, err := s.db.Exec(`UPDATE edge_jobs SET lease = ?, lease_device = ?, lease_expires = ?
		WHERE id = ? AND status = 'open' AND (lease = '' OR lease_expires <= ? OR lease_device = ?)`,
		token, device, now+ttl.Milliseconds(), id, now, device)
	if err != nil {
		return EdgeJob{}, EdgeEngine{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return EdgeJob{}, EdgeEngine{}, ErrConflict
	}
	d, _ := s.edgeDevice(device)
	eng, _ := s.deviceRuns(d, job.Kind, job.Language)
	j, err := s.EdgeJob(id)
	return j, eng, err
}

// HeartbeatEdgeJob extends a lease. ErrConflict when the lease is not the
// job's current one (expired and taken, or the job is finished).
func (s *Store) HeartbeatEdgeJob(id int64, lease string, ttl time.Duration) (EdgeJob, error) {
	res, err := s.db.Exec(`UPDATE edge_jobs SET lease_expires = ? WHERE id = ? AND status = 'open' AND lease = ? AND lease != ''`,
		s.now()+ttl.Milliseconds(), id, lease)
	if err != nil {
		return EdgeJob{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return EdgeJob{}, ErrConflict
	}
	return s.EdgeJob(id)
}

// FinishEdgeJob closes a job: done (a device's result was accepted) or
// fallback (the server does it).
func (s *Store) FinishEdgeJob(j EdgeJob) error {
	_, err := s.db.Exec(`UPDATE edge_jobs SET status = ?, engine = ?, version = ?, device_class = ?, wall_seconds = ?, audio_seconds = ?,
		done_at = ?, reason = ?, lease_expires = 0 WHERE id = ?`,
		j.Status, j.Engine, j.Version, j.DeviceClass, j.WallSeconds, j.AudioSeconds, s.now(), trunc(j.Reason, 200), j.ID)
	return err
}

// NoteEdgeRejection keeps the reason a result was refused on an open job
// and frees its lease, so it is offered again.
func (s *Store) NoteEdgeRejection(id int64, reason string) error {
	_, err := s.db.Exec(`UPDATE edge_jobs SET reason = ?, lease = '', lease_device = '', lease_expires = 0 WHERE id = ?`, trunc(reason, 200), id)
	return err
}

// DueEdgeJobs lists open jobs whose deadline has passed: the server does them.
func (s *Store) DueEdgeJobs() ([]EdgeJob, error) {
	return s.edgeJobs(`status = 'open' AND deadline_at <= ?`, s.now())
}

// EdgeJobsThisMonth counts jobs done on devices this month.
func (s *Store) EdgeJobsThisMonth() (int, error) {
	now := s.Now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM edge_jobs WHERE status = 'done' AND done_at >= ?`, start).Scan(&n)
	return n, err
}

// TranscriptsThisMonth counts our own transcripts made this month (by
// devices or the server), for the share done on devices.
func (s *Store) TranscriptsThisMonth() (int, error) {
	now := s.Now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM transcripts WHERE source = 'stt' AND created_at >= ?`, start).Scan(&n)
	return n, err
}

// AssetETag names the server's copy of an episode: the same strong
// validator the audio endpoint sends for the original file.
func AssetETag(a Asset) string {
	h := a.SHA256
	if len(h) > 16 {
		h = h[:16]
	}
	return `"o-` + strconv.FormatInt(a.EpisodeID, 10) + "-" + h + `"`
}

// PreparedAlways reports whether someone prepares this episode in full: a
// show they set to Always, or one whose episodes they nearly always play.
func (s *Store) PreparedAlways(episodeID int64) bool {
	var n int
	s.db.QueryRow(`SELECT count(*) FROM user_episodes WHERE episode_id = ? AND prepared >= ?`, episodeID, LevelAlways).Scan(&n)
	if n > 0 {
		return true
	}
	s.db.QueryRow(`SELECT count(*) FROM subscriptions sub JOIN episodes e ON e.show_id = sub.show_id
		WHERE e.id = ? AND sub.prepare = ?`, episodeID, PrepareAlways).Scan(&n)
	return n > 0
}

// EdgeDeviceCount counts devices registered in the last two weeks that
// could take a transcript job, and how many people they belong to.
func (s *Store) EdgeDeviceCount() (devices, users int) {
	s.db.QueryRow(`SELECT count(*), count(DISTINCT user_id) FROM edge_devices WHERE last_seen >= ? AND use_for_analysis = 1`,
		s.Now().Add(-edgeStale).UnixMilli()).Scan(&devices, &users)
	return
}

// EdgeTerms are names from the feed for the speech engine's vocabulary:
// the show, its author and the podcast:person names.
func (s *Store) EdgeTerms(episodeID int64) []string {
	c, err := s.AIContextFor(episodeID)
	if err != nil {
		return []string{}
	}
	seen := map[string]bool{}
	out := []string{}
	for _, t := range append([]string{c.ShowTitle, c.ShowAuthor}, c.People...) {
		t = strings.TrimSpace(t)
		if t != "" && len(t) <= 80 && !seen[strings.ToLower(t)] {
			seen[strings.ToLower(t)] = true
			out = append(out, t)
		}
		if len(out) >= 100 {
			break
		}
	}
	return out
}

func (s *Store) subscribedTo(userID, episodeID int64) bool {
	var n int
	s.db.QueryRow(`SELECT count(*) FROM subscriptions sub JOIN episodes e ON e.show_id = sub.show_id WHERE e.id = ? AND sub.user_id = ?`,
		episodeID, userID).Scan(&n)
	return n > 0
}

// ExtendEdgeDeadline moves an open job's deadline back to at, if earlier
// (the server cannot take it over yet: its speech workers are offline).
func (s *Store) ExtendEdgeDeadline(id int64, at time.Time) error {
	_, err := s.db.Exec(`UPDATE edge_jobs SET deadline_at = max(deadline_at, ?) WHERE id = ? AND status = 'open'`, at.UnixMilli(), id)
	return err
}

// CapEdgeDeadline brings an open job's deadline forward to at, if later.
func (s *Store) CapEdgeDeadline(id int64, at time.Time) error {
	_, err := s.db.Exec(`UPDATE edge_jobs SET deadline_at = min(deadline_at, ?) WHERE id = ? AND status = 'open'`, at.UnixMilli(), id)
	return err
}

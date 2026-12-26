// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------- client devices

// SeenDevice records that a user's client identified itself as a device,
// and how it applies audio settings: "device" (itself) or "server". It also
// marks the day as one the device was used (PrimaryDevice).
// maxClientDevices is how many client devices one user may have on record.
const maxClientDevices = 10

func (s *Store) SeenDevice(userID int64, device, effects string) error {
	if device == "" || len(device) > 64 {
		return nil
	}
	now := s.now()
	// At most maxClientDevices per user: any client can name a new device
	// in a header. A new one beyond the cap is ignored, unless one of the
	// user's devices has been idle for 30 days, which then makes room.
	var known, count int
	s.db.QueryRow(`SELECT count(*) FILTER (WHERE device = ?), count(*) FROM client_devices WHERE user_id = ?`, device, userID).Scan(&known, &count)
	if known == 0 && count >= maxClientDevices {
		s.db.Exec(`DELETE FROM client_devices WHERE user_id = ? AND device = (
			SELECT device FROM client_devices WHERE user_id = ? AND last_seen < ? ORDER BY last_seen LIMIT 1)`, userID, userID, now-30*24*3600*1000)
		if s.db.QueryRow(`SELECT count(*) FROM client_devices WHERE user_id = ?`, userID).Scan(&count); count >= maxClientDevices {
			return nil
		}
	}
	if _, err := s.db.Exec(`INSERT INTO client_devices (user_id, device, last_seen, effects) VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id, device) DO UPDATE SET last_seen = excluded.last_seen, effects = excluded.effects`, userID, device, now, effects); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO client_device_days (user_id, device, day) VALUES (?, ?, ?)`,
		userID, device, time.UnixMilli(now).UTC().Format("2006-01-02"))
	return err
}

// RecentDevice is the device a user used last: a client that sent its id,
// or a registered native device. "" when none is known.
func (s *Store) RecentDevice(userID int64) string {
	var d string
	s.db.QueryRow(`SELECT device FROM (
		SELECT device, last_seen FROM client_devices WHERE user_id = ?
		UNION ALL SELECT device, last_seen FROM edge_devices WHERE user_id = ?
	) ORDER BY last_seen DESC LIMIT 1`, userID, userID).Scan(&d)
	return d
}

// PrimaryDevice is the device background work for a user is done for, a
// stable choice so Voz's licence counts as few devices as it can: their
// native device (one that applies audio effects itself, or registered for
// edge jobs) used on the most days in the last 30, else their client used
// on the most days. Ties go to the lowest id, never to whichever was used
// last. Falls back to RecentDevice; "" when none is known.
func (s *Store) PrimaryDevice(userID int64) string {
	since := time.UnixMilli(s.now()).UTC().AddDate(0, 0, -30).Format("2006-01-02")
	var d string
	s.db.QueryRow(`SELECT c.device FROM client_devices c
		LEFT JOIN (SELECT device, count(*) AS n FROM client_device_days WHERE user_id = ? AND day >= ? GROUP BY device) u ON u.device = c.device
		WHERE c.user_id = ?
		ORDER BY (coalesce(u.n, 0) > 0 AND (c.effects = 'device' OR EXISTS (SELECT 1 FROM edge_devices e WHERE e.user_id = c.user_id AND e.device = c.device))) DESC,
			coalesce(u.n, 0) DESC, c.rowid
		LIMIT 1`, userID, since, userID).Scan(&d)
	if d == "" {
		// A registered native device, oldest first (never the newest name a
		// client sent: that would let made-up ids reach Voz).
		s.db.QueryRow(`SELECT device FROM edge_devices WHERE user_id = ? ORDER BY rowid LIMIT 1`, userID).Scan(&d)
	}
	return d
}

// establishedDevice: a device id Voz calls may carry for this user. A
// registered native device, one that applies audio itself, or a client
// seen on two or more days; a name first sent today is not enough.
func (s *Store) establishedDevice(userID int64, device string) bool {
	var ok bool
	s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM edge_devices WHERE user_id = ? AND device = ?)
		OR EXISTS (SELECT 1 FROM client_devices WHERE user_id = ? AND device = ? AND effects = 'device')
		OR (SELECT count(*) FROM client_device_days WHERE user_id = ? AND device = ?) >= 2`,
		userID, device, userID, device, userID, device).Scan(&ok)
	return ok
}

const aiDevicePrefix = "ai:device:"

// Why a Voz call carries the device it does.
const (
	DevicePlayed  = "played"  // the device playing the episode
	DeviceQueued  = "queued"  // the device that queued it
	DevicePrimary = "primary" // background or prefetch work: the user's primary device
	DeviceNone    = "none"
)

type notedDevice struct {
	Device string `json:"device"`
	Why    string `json:"why"`
}

// NoteAIDevice records the device an episode's AI work serves. device is
// the one that played or queued it (why says which); "" means background
// work for the user, which goes to their primary device.
func (s *Store) NoteAIDevice(episodeID, userID int64, device, why string) {
	if device == "" || len(device) > 64 || !s.establishedDevice(userID, device) {
		device, why = s.PrimaryDevice(userID), DevicePrimary
	}
	if device == "" {
		return
	}
	b, _ := json.Marshal(notedDevice{device, why})
	s.SetKV(aiDevicePrefix+strconv.FormatInt(episodeID, 10), string(b))
}

// AIDeviceFor is the end-user device an episode's Voz calls carry and why:
// the one noted when it was played or queued, else the primary device of
// someone who wants it, else of a subscriber. "" when none is known.
func (s *Store) AIDeviceFor(episodeID int64) (device, why string) {
	if v, _ := s.GetKV(aiDevicePrefix + strconv.FormatInt(episodeID, 10)); v != "" {
		var n notedDevice
		if json.Unmarshal([]byte(v), &n) == nil && n.Device != "" {
			return n.Device, n.Why
		}
		// Noted before reasons were kept: the old choice was the user's most
		// recent device, so do not trust it; fall through.
	}
	rows, err := s.db.Query(`SELECT user_id FROM (
		SELECT ue.user_id, max(ue.state_at, ue.position_at, ue.played_at) AS at, 0 AS pri FROM user_episodes ue
		WHERE ue.episode_id = ? AND (ue.state IN ('queued', 'played') OR ue.position > 0 OR ue.prepared >= ?)
		UNION ALL SELECT sub.user_id, 0, 1 FROM subscriptions sub JOIN episodes e ON e.show_id = sub.show_id WHERE e.id = ?
	) ORDER BY pri, at DESC`, episodeID, LevelAlways, episodeID)
	if err != nil {
		return "", DeviceNone
	}
	var users []int64
	for rows.Next() {
		var u int64
		if rows.Scan(&u) == nil {
			users = append(users, u)
		}
	}
	rows.Close()
	for _, u := range users {
		if d := s.PrimaryDevice(u); d != "" {
			return d, DevicePrimary
		}
	}
	return "", DeviceNone
}

// RecordVozCall logs a call to Voz or Who and the device it carried, so the
// devices a month's licence counts can be listed (VozDevices).
func (s *Store) RecordVozCall(episodeID int64, kind, engine, device, why string) {
	s.db.Exec(`INSERT INTO voz_calls (at, episode_id, kind, engine, device, why) VALUES (?, ?, ?, ?, ?, ?)`,
		s.now(), episodeID, kind, engine, device, why)
}

// VozDevice is one device that Voz calls carried in a month.
type VozDevice struct {
	Device string `json:"device"`
	Calls  int    `json:"calls"`
	Why    string `json:"why"` // the reasons seen, comma separated
}

// VozDevices lists the distinct devices Voz calls carried in a month
// ("YYYY-MM", UTC): what Desert Ant counts as licences.
func (s *Store) VozDevices(month string) ([]VozDevice, error) {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT device, count(*), group_concat(DISTINCT why) FROM voz_calls
		WHERE at >= ? AND at < ? AND engine NOT LIKE 'parakeet%' GROUP BY device ORDER BY count(*) DESC`,
		t.UnixMilli(), t.AddDate(0, 1, 0).UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VozDevice{}
	for rows.Next() {
		var d VozDevice
		if err := rows.Scan(&d.Device, &d.Calls, &d.Why); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- speakers

// SpeakerName is an automatic name for one of a transcript's speakers.
type SpeakerName struct {
	Name string `json:"name"`
	By   string `json:"by"` // intro (they said their name) | only (the feed's one person) | ai (named by the chapters call) | voice (sounds like a speaker the listener named; per listener, never stored here)
}

// PutSpeakers stores speaker ids on a transcript's segments (source: ours,
// or a timed publisher one) and the automatic names. segmentsJSON replaces
// the segments; a publisher's file as it came is kept in original_segments.
// PutSpeakers is putSpeakersTx plus an episode event for open players.
// base is the segments the labels were made from (ErrChanged if they are not
// the stored ones any more); nil replaces whatever is stored.
func (s *Store) PutSpeakers(episodeID int64, source string, base, segmentsJSON []byte, names map[string]SpeakerName) error {
	if err := s.putSpeakersTx(episodeID, source, base, segmentsJSON, names); err != nil {
		return err
	}
	s.DeleteKV(noSpeakersPrefix + strconv.FormatInt(episodeID, 10))
	s.episodeEvent(episodeID, "speakers")
	return nil
}

// ---------------------------------------------------------------- transcripts without speakers

// noSpeakersPrefix keeps why our own transcript of an episode has no
// speaker labels (the speakers job could not run, or Voz had none), until
// labels are stored or a new transcript replaces it.
const noSpeakersPrefix = "ai:nospeakers:"

// SpeakersNotTried is the reason shown for a transcript without labels and
// without a recorded reason: the speakers job never ran for it (it was
// made before speaker labels existed, say).
const SpeakersNotTried = "never tried"

// SetNoSpeakersReason records why an episode's transcript has no speaker
// labels ("" clears it).
func (s *Store) SetNoSpeakersReason(episodeID int64, reason string) {
	k := noSpeakersPrefix + strconv.FormatInt(episodeID, 10)
	if reason == "" {
		s.DeleteKV(k)
		return
	}
	s.SetKV(k, reason)
}

// NoSpeakersReason is the recorded reason, or "".
func (s *Store) NoSpeakersReason(episodeID int64) string {
	v, _ := s.GetKV(noSpeakersPrefix + strconv.FormatInt(episodeID, 10))
	return v
}

// Speakerless is one of our own transcripts without speaker labels.
type Speakerless struct {
	EpisodeID int64  `json:"episode_id"`
	Show      string `json:"show"`
	Title     string `json:"title"`
	Engine    string `json:"engine"`
	Bytes     int64  `json:"bytes"`
	HasAudio  bool   `json:"has_audio"` // the server still has the audio (diarizing needs it)
	Reason    string `json:"reason"`
	CreatedAt int64  `json:"created_at"`
}

// SpeakerlessTranscripts lists the timed transcripts speaker labels go on
// (SpeakerSource) where no segment carries a speaker id, oldest first. A
// publisher's own speaker names ("speaker") count as labels. Speaker ids
// are always "s<n>", so the segments are searched for `"speaker_id":"s`.
func (s *Store) SpeakerlessTranscripts() ([]Speakerless, error) {
	rows, err := s.db.Query(`SELECT t.episode_id, sh.title, e.title, t.engine, length(t.segments), t.created_at,
			EXISTS (SELECT 1 FROM assets a WHERE a.episode_id = t.episode_id), coalesce(kv.value, '')
		FROM transcripts t JOIN episodes e ON e.id = t.episode_id JOIN shows sh ON sh.id = e.show_id
		LEFT JOIN kv ON kv.key = ? || t.episode_id
		WHERE `+speakerSourceSQL+` AND instr(t.segments, '"speaker_id":"s') = 0 AND instr(t.segments, '"speaker":"') = 0
		ORDER BY t.created_at, t.episode_id`, noSpeakersPrefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Speakerless{}
	for rows.Next() {
		var x Speakerless
		if err := rows.Scan(&x.EpisodeID, &x.Show, &x.Title, &x.Engine, &x.Bytes, &x.CreatedAt, &x.HasAudio, &x.Reason); err != nil {
			return nil, err
		}
		if x.Reason == "" {
			x.Reason = SpeakersNotTried
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SpeakerReason is a count of transcripts without labels for one reason.
type SpeakerReason struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// SpeakersSummary counts our own transcripts without speaker labels, by
// reason (most first), for the admin.
func (s *Store) SpeakersSummary() (unlabelled int, reasons []SpeakerReason, err error) {
	xs, err := s.SpeakerlessTranscripts()
	if err != nil {
		return 0, nil, err
	}
	by := map[string]int{}
	for _, x := range xs {
		r := x.Reason
		if !x.HasAudio {
			r = "no audio copy on the server (diarizing needs it)"
		}
		by[r]++
	}
	reasons = []SpeakerReason{}
	for r, n := range by {
		reasons = append(reasons, SpeakerReason{Reason: r, Count: n})
	}
	sort.Slice(reasons, func(i, j int) bool {
		if reasons[i].Count != reasons[j].Count {
			return reasons[i].Count > reasons[j].Count
		}
		return reasons[i].Reason < reasons[j].Reason
	})
	return len(xs), reasons, nil
}

func (s *Store) putSpeakersTx(episodeID int64, source string, base, segmentsJSON []byte, names map[string]SpeakerName) error {
	if names == nil {
		names = map[string]SpeakerName{}
	}
	b, _ := json.Marshal(names)
	// Ours: new speaker segments replace the copy kept for undoing name
	// fixes. The publisher's: its file as it came is kept (PutTranscript
	// sees the same file again by it).
	keep := `''`
	if source == TranscriptFeed {
		keep = `CASE WHEN original_segments = '' THEN segments ELSE original_segments END`
	}
	res, err := s.db.Exec(`UPDATE transcripts SET original_segments = `+keep+`, segments = ?, speakers = ?, fixes = '[]'
		WHERE episode_id = ? AND source = ? AND (? IS NULL OR segments = ?)`,
		string(segmentsJSON), string(b), episodeID, source, nullable(base), nullable(base))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if base != nil && s.hasTranscript(episodeID, source) {
			return ErrChanged
		}
		return ErrNotFound
	}
	s.dropEpisodeVoices(s.db, episodeID) // new labels: new voice summaries
	return nil
}

func nullable(b []byte) any {
	if b == nil {
		return nil
	}
	return string(b)
}

func (s *Store) hasTranscript(episodeID int64, source string) bool {
	var n int
	s.db.QueryRow(`SELECT count(*) FROM transcripts WHERE episode_id = ? AND source = ?`, episodeID, source).Scan(&n)
	return n > 0
}

// TranscriptSpeakerNames returns a transcript's automatic speaker names.
func (s *Store) TranscriptSpeakerNames(episodeID int64, source string) map[string]SpeakerName {
	var raw string
	s.db.QueryRow(`SELECT speakers FROM transcripts WHERE episode_id = ? AND source = ?`, episodeID, source).Scan(&raw)
	out := map[string]SpeakerName{}
	json.Unmarshal([]byte(raw), &out)
	return out
}

// ShowSpeaker is a user's name or merge for a speaker of one episode.
type ShowSpeaker struct {
	EpisodeID  int64  `json:"episode_id"`
	Speaker    string `json:"speaker_id"`
	Name       string `json:"name,omitempty"`
	MergedInto string `json:"merged_into,omitempty"`
}

// ShowSpeakers lists a user's speaker names and merges on a show.
func (s *Store) ShowSpeakers(userID, showID int64) ([]ShowSpeaker, error) {
	return s.speakerRows(`user_id = ? AND show_id = ?`, userID, showID)
}

func (s *Store) episodeSpeakers(userID, episodeID int64) []ShowSpeaker {
	out, _ := s.speakerRows(`user_id = ? AND episode_id = ?`, userID, episodeID)
	return out
}

func (s *Store) speakerRows(where string, args ...any) ([]ShowSpeaker, error) {
	rows, err := s.db.Query(`SELECT episode_id, speaker, name, merged_into FROM speaker_names WHERE `+where+` ORDER BY episode_id, speaker`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShowSpeaker{}
	for rows.Next() {
		var x ShowSpeaker
		if err := rows.Scan(&x.EpisodeID, &x.Speaker, &x.Name, &x.MergedInto); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ShowSpeakerNames are the names a user gave speakers on a show, for
// matching in its other episodes.
func (s *Store) ShowSpeakerNames(userID, showID int64) []string {
	rows, err := s.db.Query(`SELECT DISTINCT name FROM speaker_names WHERE user_id = ? AND show_id = ? AND name != ''`, userID, showID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, n)
		}
	}
	return out
}

func validSpeaker(id string) bool { return id != "" && len(id) <= 80 }

// SetSpeaker names a speaker of an episode for a user ("" clears the name)
// or merges it into another speaker of that episode ("" unmerges). A merge
// follows chains; a loop is refused.
func (s *Store) SetSpeaker(userID, showID, episodeID int64, speaker string, name, mergedInto *string) error {
	if !validSpeaker(speaker) {
		return errors.New("speaker_id is required")
	}
	cur := ShowSpeaker{Speaker: speaker}
	s.db.QueryRow(`SELECT name, merged_into FROM speaker_names WHERE user_id = ? AND episode_id = ? AND speaker = ?`,
		userID, episodeID, speaker).Scan(&cur.Name, &cur.MergedInto)
	if name != nil {
		n := strings.TrimSpace(*name)
		if len(n) > 80 {
			return errors.New("name is too long")
		}
		cur.Name = n
	}
	if mergedInto != nil {
		into := strings.TrimSpace(*mergedInto)
		if into != "" {
			if !validSpeaker(into) {
				return errors.New("bad merge_into")
			}
			next := map[string]string{}
			for _, x := range s.episodeSpeakers(userID, episodeID) {
				next[x.Speaker] = x.MergedInto
			}
			for at, hops := into, 0; at != ""; at, hops = next[at], hops+1 {
				if at == speaker || hops > 50 {
					return errors.New("that merge would loop")
				}
			}
		}
		cur.MergedInto = into
	}
	var err error
	if cur.Name == "" && cur.MergedInto == "" {
		_, err = s.db.Exec(`DELETE FROM speaker_names WHERE user_id = ? AND episode_id = ? AND speaker = ?`, userID, episodeID, speaker)
	} else {
		_, err = s.db.Exec(`INSERT INTO speaker_names (user_id, show_id, episode_id, speaker, name, merged_into) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, episode_id, speaker) DO UPDATE SET name = excluded.name, merged_into = excluded.merged_into`,
			userID, showID, episodeID, speaker, cur.Name, cur.MergedInto)
	}
	if err != nil {
		return err
	}
	// The name the listener gave keeps this speaker's voice (voice
	// matching); a merged speaker is named by the one it was merged into.
	learnt := cur.Name
	if cur.MergedInto != "" {
		learnt = ""
	}
	s.learnVoice(userID, showID, episodeID, speaker, learnt)
	return nil
}

// TranscriptSpeaker is one speaker as a user sees a transcript.
type TranscriptSpeaker struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	By    string  `json:"by"` // you | intro | voice | only | ai | default
	Share float64 `json:"share"`
}

// ResolveSpeakers applies a user's names and merges to our transcript:
// each segment with a speaker_id gets the id it is merged into and
// "speaker", the display name; the list has each speaker, most talk first.
// A publisher's transcript keeps its own "speaker" labels.
func (s *Store) ResolveSpeakers(userID int64, t *Transcript) []TranscriptSpeaker {
	var segs []map[string]any
	if json.Unmarshal(t.Segments, &segs) != nil {
		return []TranscriptSpeaker{}
	}
	names, into := map[string]string{}, map[string]string{}
	for _, x := range s.episodeSpeakers(userID, t.EpisodeID) {
		names[x.Speaker], into[x.Speaker] = x.Name, x.MergedInto
	}
	final := func(id string) string {
		for hops := 0; into[id] != "" && hops < 50; hops++ {
			id = into[id]
		}
		return id
	}
	auto := s.TranscriptSpeakerNames(t.EpisodeID, t.Source)
	// Names from this user's own AI key fill the gaps (theirs only).
	for id, n := range s.userAutoSpeakers(userID, t.EpisodeID) {
		if auto[id].Name == "" {
			auto[id] = n
		}
	}
	// Names this user gave on the show's other episodes, when a speaker
	// here says one of them.
	if showID := s.showOf(t.EpisodeID); showID != 0 {
		if mine := s.ShowSpeakerNames(userID, showID); len(mine) > 0 {
			taken := map[string]bool{}
			for _, n := range names {
				taken[n] = true
			}
			for _, a := range auto {
				taken[a.Name] = true
			}
			for _, sg := range segs {
				id, _ := sg["speaker_id"].(string)
				text, _ := sg["text"].(string)
				if id == "" || names[id] != "" || auto[id].Name != "" {
					continue
				}
				if p := IntroducedAs(text, mine); p != "" && !taken[p] {
					auto[id] = SpeakerName{Name: p, By: "intro"}
					taken[p] = true
				}
			}
		}
	}
	// Voices this user named on the show's other episodes: a speaker
	// without their name, and without one they said themselves, who
	// sounds like one of them gets it (by voice). It beats the automatic
	// guesses (only, ai), which give way when they used the same name.
	if showID := s.showOf(t.EpisodeID); showID != 0 {
		var want []string
		seen := map[string]bool{}
		taken := map[string]bool{}
		for _, n := range names {
			if n != "" {
				taken[n] = true
			}
		}
		for _, sg := range segs {
			id, _ := sg["speaker_id"].(string)
			if id == "" {
				continue
			}
			f := final(id)
			if seen[f] {
				continue
			}
			seen[f] = true
			if a := auto[f]; a.By == "intro" {
				taken[a.Name] = true
			} else if names[f] == "" {
				want = append(want, f)
			}
		}
		for id, name := range s.voiceMatches(userID, showID, t.EpisodeID, want, taken) {
			for other, a := range auto {
				if other != id && a.By != "intro" && strings.EqualFold(a.Name, name) {
					delete(auto, other)
				}
			}
			auto[id] = SpeakerName{Name: name, By: "voice"}
		}
	}
	label := func(id string) (string, string) {
		switch {
		case names[id] != "":
			return names[id], "you"
		case auto[id].Name != "":
			return auto[id].Name, auto[id].By
		default:
			return "Speaker " + strings.TrimPrefix(id, "s"), "default"
		}
	}
	talk := map[string]float64{}
	total := 0.0
	changed := false
	for _, sg := range segs {
		id, _ := sg["speaker_id"].(string)
		if id == "" {
			continue
		}
		f := final(id)
		name, _ := label(f)
		sg["speaker_id"], sg["speaker"] = f, name
		changed = true
		st, _ := sg["start"].(float64)
		en, _ := sg["end"].(float64)
		d := max(en-st, 0.1)
		talk[f] += d
		total += d
	}
	if changed {
		if b, err := json.Marshal(segs); err == nil {
			t.Segments = b
		}
	}
	out := make([]TranscriptSpeaker, 0, len(talk))
	for id, d := range talk {
		name, by := label(id)
		out = append(out, TranscriptSpeaker{ID: id, Name: name, By: by, Share: float64(int(d/total*1000)) / 1000})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Share > out[j].Share })
	return out
}

var reIntro = regexp.MustCompile(`(?i)\b(?:i'm|i am|this is|my name is|it's me,?)\s+([\p{Lu}][\p{L}'’-]+(?:\s+[\p{Lu}][\p{L}'’-]+)?)`)

// IntroducedAs returns the person from names a speaker introduces
// themselves as in text ("I'm Casey", "this is Marco Arment"): the full
// name, or a first name only one of them has. "" when none.
func IntroducedAs(text string, names []string) string {
	for _, m := range reIntro.FindAllStringSubmatch(text, -1) {
		said := strings.ToLower(strings.TrimSpace(m[1]))
		first := strings.Fields(said)[0]
		var byFirst []string
		for _, p := range names {
			lp := strings.ToLower(p)
			if lp == said {
				return p
			}
			if f := strings.Fields(lp); len(f) > 0 && f[0] == first {
				byFirst = append(byFirst, p)
			}
		}
		if len(byFirst) == 1 {
			return byFirst[0]
		}
	}
	return ""
}

func (s *Store) showOf(episodeID int64) int64 {
	var id int64
	s.db.QueryRow(`SELECT show_id FROM episodes WHERE id = ?`, episodeID).Scan(&id)
	return id
}

// AddAutoSpeakerNames adds automatic names to our own transcript's speakers
// without touching the segments. Names already there (intro, only) stay:
// a speaker who said their name keeps it.
func (s *Store) AddAutoSpeakerNames(episodeID int64, names map[string]SpeakerName) error {
	have := s.TranscriptSpeakerNames(episodeID, TranscriptSTT)
	changed := false
	for id, n := range names {
		if have[id].Name == "" && n.Name != "" {
			have[id] = n
			changed = true
		}
	}
	if !changed {
		return nil
	}
	b, _ := json.Marshal(have)
	res, err := s.db.Exec(`UPDATE transcripts SET speakers = ? WHERE episode_id = ? AND source = ?`, string(b), episodeID, TranscriptSTT)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.episodeEvent(episodeID, "speakers")
	return nil
}

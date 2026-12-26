// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
)

// ---------------------------------------------------------------- voice matching
//
// Speakers are labelled per episode (s1, s2...), so a name a listener gives
// holds for that episode only. Voice matching carries it over: each
// labelled speaker gets a voice summary (an embedding from Parakeet), a name
// a listener gives keeps that speaker's voice under the name for them and
// that show (voices), and a speaker of another episode whose voice is close
// enough to a kept one gets the name, shown as "by voice" and correctable
// like any other automatic name. A name the speaker says themselves
// ("I'm Casey") wins over a voice match, and the listener's own names win
// over both. Voice summaries never leave the server.

// VoiceMatchThreshold is the cosine similarity a speaker's voice needs with
// a learnt voice to get its name. Calibrated in December 2026 on one
// server's 12 labelled episodes (48 speakers with 8 s or more of speech):
// the same person in two episodes scored 0.897 to 0.987 (10 pairs), two
// different people at most 0.591 (289 pairs), so 0.75 sits in the middle of
// the gap.
var VoiceMatchThreshold = 0.75

// VoiceMatchMargin: the best learnt voice must beat the next one by this
// much, so two similar voices on one show are not confused.
var VoiceMatchMargin = 0.05

// MinVoiceSeconds is the least speech a voice summary is used from: less
// is too unreliable to match or learn from.
const MinVoiceSeconds = 8.0

// EpisodeVoice is one speaker's voice summary.
type EpisodeVoice struct {
	Speaker   string
	Model     string
	Embedding []float32
	Seconds   float64
}

func packVoice(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}
	return b
}

func unpackVoice(b []byte) []float32 {
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v
}

func unitVoice(v []float32) []float32 {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	if n == 0 {
		return v
	}
	n = math.Sqrt(n)
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(float64(x) / n)
	}
	return out
}

// VoiceSimilarity is the cosine similarity of two unit vectors (0 when
// their sizes differ).
func VoiceSimilarity(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var d float64
	for i := range a {
		d += float64(a[i]) * float64(b[i])
	}
	return d
}

// PutEpisodeVoices replaces an episode's voice summaries, then brings the
// learnt voices made from this episode up to date. labels is the transcript's
// segments the summaries were made from: when they are not the stored ones
// any more (new labels meanwhile), nothing is stored and ErrChanged returned.
func (s *Store) PutEpisodeVoices(episodeID int64, labels []byte, vs []EpisodeVoice) error {
	err := s.tx(func(tx *sql.Tx) error {
		var cur string
		if err := tx.QueryRow(`SELECT segments FROM transcripts WHERE episode_id = ? AND source = ?`, episodeID, s.SpeakerSource(episodeID)).Scan(&cur); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if !sameSpeakerLayout([]byte(cur), labels) {
			return ErrChanged
		}
		if _, err := tx.Exec(`DELETE FROM episode_voices WHERE episode_id = ?`, episodeID); err != nil {
			return err
		}
		for _, v := range vs {
			if _, err := tx.Exec(`INSERT INTO episode_voices (episode_id, speaker, model, embedding, seconds, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
				episodeID, v.Speaker, v.Model, packVoice(unitVoice(v.Embedding)), v.Seconds, s.now()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.relearnFromEpisode(episodeID)
	return nil
}

// sameSpeakerLayout: two segment lists give the same speakers the same
// times (name fixes may have changed the words since).
func sameSpeakerLayout(a, b []byte) bool {
	type seg struct {
		Start   float64 `json:"start"`
		End     float64 `json:"end"`
		Speaker string  `json:"speaker_id"`
	}
	var x, y []seg
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil || len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// EpisodeVoices are an episode's voice summaries by speaker.
func (s *Store) EpisodeVoices(episodeID int64) map[string]EpisodeVoice {
	rows, err := s.db.Query(`SELECT speaker, model, embedding, seconds FROM episode_voices WHERE episode_id = ?`, episodeID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := map[string]EpisodeVoice{}
	for rows.Next() {
		var v EpisodeVoice
		var b []byte
		if rows.Scan(&v.Speaker, &v.Model, &b, &v.Seconds) == nil {
			v.Embedding = unpackVoice(b)
			out[v.Speaker] = v
		}
	}
	return out
}

// HasEpisodeVoices reports whether an episode has voice summaries.
func (s *Store) HasEpisodeVoices(episodeID int64) bool {
	var ok bool
	s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM episode_voices WHERE episode_id = ?)`, episodeID).Scan(&ok)
	return ok
}

// dropEpisodeVoices removes an episode's voice summaries (its speaker labels
// changed).
func (s *Store) dropEpisodeVoices(q interface {
	Exec(string, ...any) (sql.Result, error)
}, episodeID int64) {
	q.Exec(`DELETE FROM episode_voices WHERE episode_id = ?`, episodeID)
}

// VoicelessEpisodes lists episodes whose labelled transcript (SpeakerSource) has speaker labels
// but no voice summaries, and whose audio the server still has, newest
// first (phon ai voices --missing).
func (s *Store) VoicelessEpisodes() ([]int64, error) {
	rows, err := s.db.Query(`SELECT t.episode_id FROM transcripts t
		WHERE ` + speakerSourceSQL + ` AND instr(t.segments, '"speaker_id":"s') > 0
		AND NOT EXISTS (SELECT 1 FROM episode_voices v WHERE v.episode_id = t.episode_id)
		AND EXISTS (SELECT 1 FROM assets a WHERE a.episode_id = t.episode_id)
		ORDER BY t.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- learnt voices

type voiceSource struct {
	Episode int64
	Speaker string
}

func (v voiceSource) MarshalJSON() ([]byte, error) { return json.Marshal([]any{v.Episode, v.Speaker}) }

func (v *voiceSource) UnmarshalJSON(b []byte) error {
	var x []json.RawMessage
	if err := json.Unmarshal(b, &x); err != nil || len(x) != 2 {
		return errors.New("bad voice source")
	}
	if err := json.Unmarshal(x[0], &v.Episode); err != nil {
		return err
	}
	return json.Unmarshal(x[1], &v.Speaker)
}

// Voice is a learnt voice as its listener sees it (never the embedding).
type Voice struct {
	ID        int64  `json:"id"`
	ShowID    int64  `json:"show_id"`
	ShowTitle string `json:"show_title"`
	Name      string `json:"name"`
	Episodes  int    `json:"episodes"` // episodes it was learnt from
	Ready     bool   `json:"ready"`    // false until one of them has a voice summary
	UpdatedAt int64  `json:"updated_at"`
}

// Voices lists a user's learnt voices, on one show (showID > 0) or all,
// by show and name.
func (s *Store) Voices(userID, showID int64) ([]Voice, error) {
	rows, err := s.db.Query(`SELECT v.id, v.show_id, sh.title, v.name, v.sources, v.embedding IS NOT NULL, v.updated_at
		FROM voices v JOIN shows sh ON sh.id = v.show_id
		WHERE v.user_id = ? AND (? = 0 OR v.show_id = ?)
		ORDER BY sh.title COLLATE NOCASE, v.name COLLATE NOCASE`, userID, showID, showID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Voice{}
	for rows.Next() {
		var v Voice
		var src string
		if err := rows.Scan(&v.ID, &v.ShowID, &v.ShowTitle, &v.Name, &src, &v.Ready, &v.UpdatedAt); err != nil {
			return nil, err
		}
		var xs []voiceSource
		json.Unmarshal([]byte(src), &xs)
		eps := map[int64]bool{}
		for _, x := range xs {
			eps[x.Episode] = true
		}
		v.Episodes = len(eps)
		out = append(out, v)
	}
	return out, rows.Err()
}

// ForgetVoice deletes one of a user's learnt voices. The names the user gave
// stay; only matching by voice stops (until they name that person again).
func (s *Store) ForgetVoice(userID, voiceID int64) (showID int64, err error) {
	err = s.db.QueryRow(`DELETE FROM voices WHERE id = ? AND user_id = ? RETURNING show_id`, voiceID, userID).Scan(&showID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return showID, err
}

// learnVoice moves a speaker of an episode to the voice named name ("" only
// removes it from whichever voice had it), then recomputes the voices
// touched. Called when a user names, renames or unnames a speaker.
func (s *Store) learnVoice(userID, showID, episodeID int64, speaker, name string) {
	src := voiceSource{episodeID, speaker}
	type row struct {
		id      int64
		name    string
		sources []voiceSource
	}
	rows, err := s.db.Query(`SELECT id, name, sources FROM voices WHERE user_id = ? AND show_id = ?`, userID, showID)
	if err != nil {
		return
	}
	var all []row
	for rows.Next() {
		var r row
		var raw string
		if rows.Scan(&r.id, &r.name, &raw) == nil {
			json.Unmarshal([]byte(raw), &r.sources)
			all = append(all, r)
		}
	}
	rows.Close()
	name = strings.TrimSpace(name)
	found := false
	for _, r := range all {
		has := false
		kept := r.sources[:0:0]
		for _, x := range r.sources {
			if x == src {
				has = true
				continue
			}
			kept = append(kept, x)
		}
		if strings.EqualFold(r.name, name) && name != "" {
			found = true
			if !has {
				kept = append(kept, src)
			}
			s.saveVoice(r.id, kept)
			continue
		}
		if has {
			if len(kept) == 0 {
				s.db.Exec(`DELETE FROM voices WHERE id = ?`, r.id)
			} else {
				s.saveVoice(r.id, kept)
			}
		}
	}
	if !found && name != "" {
		var id int64
		if s.db.QueryRow(`INSERT INTO voices (user_id, show_id, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?) RETURNING id`,
			userID, showID, name, s.now(), s.now()).Scan(&id) == nil {
			s.saveVoice(id, []voiceSource{src})
		}
	}
}

// saveVoice stores a voice's sources and its embedding: the average of the
// sources' voice summaries (each of at least MinVoiceSeconds), all from one
// model. NULL while none has a summary yet.
func (s *Store) saveVoice(id int64, sources []voiceSource) {
	byModel := map[string][][]float32{}
	cache := map[int64]map[string]EpisodeVoice{}
	for _, x := range sources {
		if cache[x.Episode] == nil {
			cache[x.Episode] = s.EpisodeVoices(x.Episode)
		}
		if v, ok := cache[x.Episode][x.Speaker]; ok && v.Seconds >= MinVoiceSeconds {
			byModel[v.Model] = append(byModel[v.Model], v.Embedding)
		}
	}
	model, best := "", 0
	for m, es := range byModel {
		if len(es) > best || (len(es) == best && m < model) {
			model, best = m, len(es)
		}
	}
	var emb any // NULL
	if best > 0 {
		es := byModel[model]
		sum := make([]float32, len(es[0]))
		for _, e := range es {
			for i := range sum {
				if i < len(e) {
					sum[i] += e[i]
				}
			}
		}
		emb = packVoice(unitVoice(sum))
	}
	b, _ := json.Marshal(sources)
	s.db.Exec(`UPDATE voices SET sources = ?, model = ?, embedding = ?, updated_at = ? WHERE id = ?`, string(b), model, emb, s.now(), id)
}

// relearnFromEpisode recomputes every learnt voice with a source in the
// episode: its voice summaries were just made (or remade).
func (s *Store) relearnFromEpisode(episodeID int64) {
	rows, err := s.db.Query(`SELECT v.id, v.sources FROM voices v JOIN episodes e ON e.show_id = v.show_id WHERE e.id = ?`, episodeID)
	if err != nil {
		return
	}
	type row struct {
		id      int64
		sources []voiceSource
	}
	var todo []row
	for rows.Next() {
		var r row
		var raw string
		if rows.Scan(&r.id, &raw) == nil && json.Unmarshal([]byte(raw), &r.sources) == nil {
			for _, x := range r.sources {
				if x.Episode == episodeID {
					todo = append(todo, r)
					break
				}
			}
		}
	}
	rows.Close()
	for _, r := range todo {
		s.saveVoice(r.id, r.sources)
	}
}

type learntVoice struct {
	name      string
	model     string
	embedding []float32
	sources   map[voiceSource]bool
}

func (s *Store) learntVoices(userID, showID int64) []learntVoice {
	rows, err := s.db.Query(`SELECT name, model, embedding, sources FROM voices WHERE user_id = ? AND show_id = ? AND embedding IS NOT NULL`, userID, showID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []learntVoice
	for rows.Next() {
		var v learntVoice
		var b []byte
		var raw string
		if rows.Scan(&v.name, &v.model, &b, &raw) != nil {
			continue
		}
		v.embedding = unpackVoice(b)
		var xs []voiceSource
		json.Unmarshal([]byte(raw), &xs)
		v.sources = map[voiceSource]bool{}
		for _, x := range xs {
			v.sources[x] = true
		}
		out = append(out, v)
	}
	return out
}

// voiceMatches names speakers of an episode by a user's learnt voices on the
// show: each speaker in want whose voice is at least VoiceMatchThreshold
// like a learnt one, and VoiceMatchMargin more like it than any other,
// gets its name. Best matches first; each name and speaker is used once,
// and names in taken are not given.
func (s *Store) voiceMatches(userID, showID, episodeID int64, want []string, taken map[string]bool) map[string]string {
	if len(want) == 0 {
		return nil
	}
	learnt := s.learntVoices(userID, showID)
	if len(learnt) == 0 {
		return nil
	}
	mine := s.EpisodeVoices(episodeID)
	type cand struct {
		speaker, name string
		score         float64
	}
	var cs []cand
	for _, sp := range want {
		ev, ok := mine[sp]
		if !ok || ev.Seconds < MinVoiceSeconds {
			continue
		}
		best, second := cand{speaker: sp, score: -1}, -1.0
		for _, lv := range learnt {
			if lv.model != ev.Model || lv.sources[voiceSource{episodeID, sp}] {
				continue
			}
			sc := VoiceSimilarity(ev.Embedding, lv.embedding)
			if sc > best.score {
				second = best.score
				best.name, best.score = lv.name, sc
			} else if sc > second {
				second = sc
			}
		}
		if best.score >= VoiceMatchThreshold && best.score-second >= VoiceMatchMargin {
			cs = append(cs, best)
		}
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].score > cs[j].score })
	out := map[string]string{}
	used := map[string]bool{}
	for n := range taken {
		used[strings.ToLower(n)] = true
	}
	for _, c := range cs {
		if out[c.speaker] != "" || used[strings.ToLower(c.name)] {
			continue
		}
		out[c.speaker] = c.name
		used[strings.ToLower(c.name)] = true
	}
	return out
}

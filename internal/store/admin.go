// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ErrLastAdmin is returned when a change would leave the server without an admin.
var ErrLastAdmin = errors.New("there must be at least one admin")

// AdminUser is an account as the admin area lists it.
type AdminUser struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	IsAdmin       bool     `json:"is_admin"`
	CreatedAt     int64    `json:"created_at"`
	LastSeenAt    int64    `json:"last_seen_at"`
	Subscriptions int      `json:"subscriptions"`
	Passkeys      int      `json:"passkeys"`
	PasskeyNames  []string `json:"passkey_names"`
	StorageBytes  int64    `json:"storage_bytes"`   // audio this user's episodes hold
	StorageLimit  int64    `json:"storage_limit"`   // -1 = server default, 0 = none
	AILimitMicros int64    `json:"ai_limit_micros"` // -1 = server default, 0 = none
	AIThisMonth   int64    `json:"ai_month_micros"` // spend this month
	NativeDevices int      `json:"native_devices"`  // native app installs registered for APNs
	AICovered     bool     `json:"ai_covered"`      // the server's AI key pays for their shows (admins always)
	AITrusted     bool     `json:"ai_trusted"`      // results from their own key are shared
}

func (s *Store) ListUsers() ([]AdminUser, error) {
	rows, err := s.db.Query(`SELECT u.id, u.name, u.is_admin, u.created_at,
		coalesce((SELECT max(last_seen_at) FROM sessions WHERE user_id = u.id), 0),
		(SELECT count(*) FROM subscriptions WHERE user_id = u.id),
		(SELECT count(*) FROM credentials WHERE user_id = u.id),
		coalesce((SELECT group_concat(name, char(31)) FROM credentials WHERE user_id = u.id AND name != ''), ''),
		u.storage_limit, u.ai_limit_micros, u.is_admin OR u.ai_covered, u.is_admin OR u.ai_covered OR u.ai_trusted
		FROM users u ORDER BY u.created_at, u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminUser{}
	for rows.Next() {
		var u AdminUser
		var names string
		if err := rows.Scan(&u.ID, &u.Name, &u.IsAdmin, &u.CreatedAt, &u.LastSeenAt, &u.Subscriptions, &u.Passkeys, &names, &u.StorageLimit, &u.AILimitMicros, &u.AICovered, &u.AITrusted); err != nil {
			return nil, err
		}
		u.PasskeyNames = []string{}
		if names != "" {
			u.PasskeyNames = strings.Split(names, "\x1f")
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		s.db.QueryRow(`SELECT count(*) FROM apns_devices WHERE user_id = ?`, out[i].ID).Scan(&out[i].NativeDevices)
		out[i].StorageBytes, _ = s.UserAudioBytes(out[i].ID)
		if us, err := s.AIUsageThisMonth(out[i].ID); err == nil {
			for _, u := range us {
				out[i].AIThisMonth += u.CostMicros
			}
		}
	}
	return out, nil
}

func otherAdmins(tx *sql.Tx, userID int64) (int, error) {
	var n int
	err := tx.QueryRow(`SELECT count(*) FROM users WHERE is_admin = 1 AND id != ?`, userID).Scan(&n)
	return n, err
}

// SetAdmin changes a user's role. The last admin cannot be demoted.
func (s *Store) SetAdmin(userID int64, admin bool) error {
	return s.tx(func(tx *sql.Tx) error {
		if !admin {
			if n, err := otherAdmins(tx, userID); err != nil {
				return err
			} else if n == 0 {
				return ErrLastAdmin
			}
		}
		res, err := tx.Exec(`UPDATE users SET is_admin = ? WHERE id = ?`, b2i(admin), userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// DeleteUser removes an account and everything of its own (subscriptions,
// positions, rules, passkeys, sessions, AI keys). The last admin cannot be deleted.
func (s *Store) DeleteUser(userID int64) error {
	return s.tx(func(tx *sql.Tx) error {
		var isAdmin bool
		if err := tx.QueryRow(`SELECT is_admin FROM users WHERE id = ?`, userID).Scan(&isAdmin); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if isAdmin {
			if n, err := otherAdmins(tx, userID); err != nil {
				return err
			} else if n == 0 {
				return ErrLastAdmin
			}
		}
		for _, q := range []string{`DELETE FROM ai_keys WHERE owner = ?`, `DELETE FROM ai_usage WHERE user_id = ?`,
			`DELETE FROM chapters WHERE owner_id = ? AND owner_id <> 0`, // own-key chapters (no foreign key)
			`DELETE FROM kv WHERE key = '` + demoUserKey + `' AND value = CAST(? AS TEXT)`,
			`DELETE FROM users WHERE id = ?`} {
			if _, err := tx.Exec(q, userID); err != nil {
				return err
			}
		}
		return nil
	})
}

// JobCount is the number of jobs of a kind in a state.
type JobCount struct {
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Count  int    `json:"count"`
}

// JobInfo is one job for the admin's queue view. Payloads hold only ids.
type JobInfo struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	Payload    string `json:"payload"`
	Attempts   int    `json:"attempts"`
	Priority   int    `json:"priority"`
	RunAfter   int64  `json:"run_after"`
	CreatedAt  int64  `json:"created_at"`
	FinishedAt int64  `json:"finished_at"`
	LastError  string `json:"last_error,omitempty"`
}

// openFailure is the SQL condition (on table alias j) for a failed job that
// still needs attention. Not one: a cancelled job (cancelled on purpose,
// not a failure), or one whose work a later run did after all (a newer job
// of the same kind for the same episode finished, or, for transcription,
// the episode now has the transcript).
const openFailure = `j.status = 'failed' AND j.last_error NOT LIKE 'cancelled%'
	AND NOT EXISTS (SELECT 1 FROM jobs n WHERE n.kind = j.kind AND n.id > j.id AND n.status = 'done'
		AND json_extract(n.payload, '$.episode') IS json_extract(j.payload, '$.episode'))
	AND NOT (j.kind = 'ai.transcribe' AND EXISTS (SELECT 1 FROM transcripts t
		WHERE t.episode_id = json_extract(j.payload, '$.episode') AND t.timed = 1))
	AND NOT (j.kind = 'transcript' AND EXISTS (SELECT 1 FROM transcripts t
		WHERE t.episode_id = json_extract(j.payload, '$.episode') AND t.source = 'feed'))`

// JobOverview returns counts per kind and state, plus the unfinished jobs
// and the failures that still need attention (openFailure): cancelled and
// superseded ones are neither counted nor listed.
func (s *Store) JobOverview(limit int) ([]JobCount, []JobInfo, error) {
	rows, err := s.db.Query(`SELECT kind, status, count(*) FROM jobs j WHERE j.status != 'failed' OR (` + openFailure + `)
		GROUP BY kind, status ORDER BY kind, status`)
	if err != nil {
		return nil, nil, err
	}
	counts := []JobCount{}
	for rows.Next() {
		var c JobCount
		if err := rows.Scan(&c.Kind, &c.Status, &c.Count); err != nil {
			rows.Close()
			return nil, nil, err
		}
		counts = append(counts, c)
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT id, kind, status, payload, attempts, priority, run_after, created_at, finished_at, last_error FROM jobs j
		WHERE status IN ('running', 'queued') OR (`+openFailure+`)
		ORDER BY CASE status WHEN 'running' THEN 0 WHEN 'queued' THEN 1 ELSE 2 END, priority DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	jobs := []JobInfo{}
	for rows.Next() {
		var j JobInfo
		if err := rows.Scan(&j.ID, &j.Kind, &j.Status, &j.Payload, &j.Attempts, &j.Priority, &j.RunAfter, &j.CreatedAt, &j.FinishedAt, &j.LastError); err != nil {
			return nil, nil, err
		}
		jobs = append(jobs, j)
	}
	return counts, jobs, rows.Err()
}

// RetryJob puts a failed job back in the queue with fresh attempts.
func (s *Store) RetryJob(id int64) error {
	res, err := s.db.Exec(`UPDATE jobs SET status = 'queued', attempts = 0, run_after = 0, finished_at = 0 WHERE id = ? AND status = 'failed'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FeedHealth is one feed's polling state. It never includes the feed URL.
type FeedHealth struct {
	ID            int64  `json:"id"`
	Title         string `json:"title"`
	Host          string `json:"host"`
	Private       bool   `json:"private"`
	Subscribers   int    `json:"subscribers"`
	Episodes      int    `json:"episodes"`
	LastFetchAt   int64  `json:"last_fetch_at"`
	LastOKAt      int64  `json:"last_ok_at"`
	LastEpisodeAt int64  `json:"last_episode_at"`
	NextFetchAt   int64  `json:"next_fetch_at"`
	FailCount     int    `json:"fail_count"`
	LastError     string `json:"last_error,omitempty"`
	UsesPodping   bool   `json:"uses_podping"`
}

// FeedHealthList lists every feed, failing ones first.
func (s *Store) FeedHealthList() ([]FeedHealth, error) {
	rows, err := s.db.Query(`SELECT s.id, s.title, s.feed_host, s.private,
		(SELECT count(*) FROM subscriptions WHERE show_id = s.id), (SELECT count(*) FROM episodes WHERE show_id = s.id),
		s.last_fetch_at, s.last_ok_at, s.last_episode_at, s.next_fetch_at, s.fail_count, s.last_error, s.uses_podping
		FROM shows s ORDER BY s.fail_count DESC, s.title COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FeedHealth{}
	for rows.Next() {
		var f FeedHealth
		if err := rows.Scan(&f.ID, &f.Title, &f.Host, &f.Private, &f.Subscribers, &f.Episodes, &f.LastFetchAt, &f.LastOKAt,
			&f.LastEpisodeAt, &f.NextFetchAt, &f.FailCount, &f.LastError, &f.UsesPodping); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// StorageStats is what the server is holding on disk.
type StorageStats struct {
	DatabaseBytes   int64 `json:"database_bytes"`
	Assets          int   `json:"assets"`
	AssetBytes      int64 `json:"asset_bytes"`
	Renditions      int   `json:"renditions"`
	RenditionBytes  int64 `json:"rendition_bytes"`
	Shows           int   `json:"shows"`
	Episodes        int   `json:"episodes"`
	Transcripts     int   `json:"transcripts"`
	TranscriptBytes int64 `json:"transcript_bytes"`
	// Audio removed because nobody needed it any more (UnusedAudio), in total.
	FreedEpisodes int   `json:"freed_episodes"`
	FreedBytes    int64 `json:"freed_bytes"`
}

func (s *Store) Storage() (StorageStats, error) {
	var st StorageStats
	err := s.db.QueryRow(`SELECT
		(SELECT page_count * page_size FROM pragma_page_count(), pragma_page_size()),
		(SELECT count(*) FROM assets), (SELECT coalesce(sum(bytes), 0) FROM assets),
		(SELECT count(*) FROM renditions WHERE status = 'ready'), (SELECT coalesce(sum(bytes), 0) FROM renditions WHERE status = 'ready'),
		(SELECT count(*) FROM shows), (SELECT count(*) FROM episodes),
		(SELECT count(*) FROM transcripts), (SELECT coalesce(sum(length(segments)), 0) FROM transcripts)`).
		Scan(&st.DatabaseBytes, &st.Assets, &st.AssetBytes, &st.Renditions, &st.RenditionBytes, &st.Shows, &st.Episodes, &st.Transcripts, &st.TranscriptBytes)
	if err == nil {
		s.db.QueryRow(`SELECT coalesce(json_extract(value, '$.episodes'), 0), coalesce(json_extract(value, '$.bytes'), 0) FROM kv WHERE key = 'audio:freed'`).
			Scan(&st.FreedEpisodes, &st.FreedBytes)
	}
	return st, err
}

// ---------------------------------------------------------------- AI providers

// The AI stack is fixed (design notes "Simple AI configuration"): Desert Ant Voz
// (with Ear and Who) for transcripts, language and speakers, Parakeet only as
// the fallback when Voz fails, and Anthropic for chapters (Sonnet, low effort,
// batch) and sponsor reads (Haiku). The only key is Anthropic's.
var (
	AIProviders = map[string]bool{"anthropic": true}
	AITasks     = map[string]bool{"transcribe": true, "chapters": true, "sponsors": true}

	// VozURL and ParakeetURL are the speech services in the compose stack
	// (PHON_VOZ_URL, PHON_PARAKEET_URL; "" turns the fallback off).
	VozURL = "" // Voz is optional: set PHON_VOZ_URL (compose: http://voz:8080/v1)
	// WorkerToken (PHON_WORKER_TOKEN) is sent to the speech workers as a
	// bearer token; they require it when they have one set.
	WorkerToken = ""
	ParakeetURL = "http://parakeet:8080/v1"
	// AnthropicURL overrides Anthropic's address (tests).
	AnthropicURL = ""
)

// AIStack is what runs each AI job. The Anthropic tasks' Model is their
// default choice: the family's newest model (aimodels.go); the admin may pin
// another.
var AIStack = map[string]AIModel{
	"transcribe": {Task: "transcribe", Provider: "desertant", Model: "voz"},
	"chapters":   {Task: "chapters", Provider: "anthropic", Model: LatestPrefix + FamilySonnet},
	"sponsors":   {Task: "sponsors", Provider: "anthropic", Model: LatestPrefix + FamilyHaiku},
}

// AIKey is a configured provider. The key itself is never returned.
type AIKey struct {
	Provider  string `json:"provider"`
	HasKey    bool   `json:"has_key"`
	Last4     string `json:"last4,omitempty"`
	UpdatedAt int64  `json:"updated_at"`
}

// AIModel says which provider and model does a task.
type AIModel struct {
	Task     string `json:"role"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// SetAIKey stores the server's key for a provider (Anthropic).
func (s *Store) SetAIKey(provider, key string) error {
	if !AIProviders[provider] {
		return fmt.Errorf("unknown provider %q", provider)
	}
	if key == "" {
		return errors.New("key is required")
	}
	last4 := ""
	if len(key) >= 12 { // never reveal a meaningful share of a short key
		last4 = key[len(key)-4:]
	}
	_, err := s.db.Exec(`INSERT INTO ai_keys (owner, provider, base_url, key_enc, key_last4, updated_at) VALUES (0, ?, '', ?, ?, ?)
		ON CONFLICT(owner, provider) DO UPDATE SET key_enc = excluded.key_enc, key_last4 = excluded.key_last4,
			updated_at = excluded.updated_at`, provider, s.seal(key), last4, s.now())
	return err
}

func (s *Store) DeleteAIKey(provider string) error {
	_, err := s.db.Exec(`DELETE FROM ai_keys WHERE owner = 0 AND provider = ?`, provider)
	return err
}

// AIKeys lists the server's keys.
func (s *Store) AIKeys() ([]AIKey, error) {
	rows, err := s.db.Query(`SELECT provider, key_enc IS NOT NULL, key_last4, updated_at FROM ai_keys WHERE owner = 0 ORDER BY provider`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AIKey{}
	for rows.Next() {
		var k AIKey
		if err := rows.Scan(&k.Provider, &k.HasKey, &k.Last4, &k.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// AIChoice is everything needed to call a provider for a task.
type AIChoice struct {
	Provider, Model, BaseURL string
	Key                      string // decrypted: never log it
	UserKey                  bool   // always false: users no longer bring keys
}

// ResolveAI returns what runs a task. Transcription needs no key (the voz
// service holds Desert Ant's); chapters and sponsors need the Anthropic key,
// ErrNotFound without it. userID is kept for the spend limits.
func (s *Store) ResolveAI(_ int64, task string) (AIChoice, error) {
	m, ok := AIStack[task]
	if !ok {
		return AIChoice{}, ErrNotFound
	}
	c := AIChoice{Provider: m.Provider, Model: m.Model}
	if task == "transcribe" {
		c.Key = WorkerToken
		switch {
		case VozURL != "":
			c.BaseURL = VozURL
		case ParakeetURL != "":
			// No Voz: Parakeet (open) transcribes on its own.
			c.Provider, c.Model, c.BaseURL = "parakeet", "parakeet", ParakeetURL
		default:
			return c, ErrNotFound
		}
		return c, nil
	}
	c.Model = s.TaskModel(task)
	base, key, err := s.AIKeyFor(0, m.Provider)
	if err != nil {
		return c, err
	}
	if key == "" {
		return c, ErrNotFound
	}
	c.BaseURL, c.Key = base, key
	if AnthropicURL != "" {
		c.BaseURL = AnthropicURL
	}
	return c, nil
}

// TagCount says how many shows use a Podcasting 2.0 feature.
type TagCount struct {
	Tag   string
	Shows int
}

// MetaTagCounts counts shows by the Podcasting 2.0 data found in the channel
// or in any stored episode. For diagnostics.
func (s *Store) MetaTagCounts() []TagCount {
	out := []TagCount{}
	for tag, where := range map[string]string{
		"transcript":          `EXISTS (SELECT 1 FROM episodes e WHERE e.show_id = s.id AND json_extract(e.meta, '$.transcripts') IS NOT NULL)`,
		"chapters":            `EXISTS (SELECT 1 FROM episodes e WHERE e.show_id = s.id AND (json_extract(e.meta, '$.chapters') IS NOT NULL OR json_extract(e.meta, '$.inline_chapters') IS NOT NULL))`,
		"person":              `EXISTS (SELECT 1 FROM episode_people p WHERE p.show_id = s.id)`,
		"soundbite":           `EXISTS (SELECT 1 FROM episodes e WHERE e.show_id = s.id AND json_extract(e.meta, '$.soundbites') IS NOT NULL)`,
		"alternate_enclosure": `EXISTS (SELECT 1 FROM episodes e WHERE e.show_id = s.id AND json_extract(e.meta, '$.alternate_enclosures') IS NOT NULL)`,
		"social_interact":     `EXISTS (SELECT 1 FROM episodes e WHERE e.show_id = s.id AND json_extract(e.meta, '$.social_interact') IS NOT NULL)`,
		"location":            `json_extract(s.meta, '$.locations') IS NOT NULL OR EXISTS (SELECT 1 FROM episodes e WHERE e.show_id = s.id AND json_extract(e.meta, '$.locations') IS NOT NULL)`,
		"podroll":             `json_extract(s.meta, '$.podroll') IS NOT NULL`,
		"funding":             `json_extract(s.meta, '$.funding') IS NOT NULL`,
		"update_frequency":    `json_extract(s.meta, '$.update_frequency') IS NOT NULL`,
		"podcast_guid":        `s.podcast_guid != ''`,
	} {
		var n int
		if s.db.QueryRow(`SELECT count(*) FROM shows s WHERE `+where).Scan(&n) == nil {
			out = append(out, TagCount{tag, n})
		}
	}
	return out
}

// OperatorName is the first admin's account name ("" if there is none).
func (s *Store) OperatorName() string {
	var n string
	s.db.QueryRow(`SELECT name FROM users WHERE is_admin = 1 ORDER BY id LIMIT 1`).Scan(&n)
	return n
}

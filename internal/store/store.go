// SPDX-License-Identifier: AGPL-3.0-or-later

// Package store is Phon's SQLite persistence.
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrNotFound is returned when a row a caller asked for does not exist (or is not theirs).
var ErrNotFound = errors.New("not found")

// ErrChanged: the transcript's segments are no longer the ones the caller
// read (another job wrote them meanwhile). Read again and redo the work.
var ErrChanged = errors.New("transcript changed meanwhile")

// Store wraps the database. It is safe for concurrent use.
type Store struct {
	db  *sql.DB
	box cipher.AEAD
	// Now is the clock, replaceable in tests.
	Now func() time.Time
	// EpisodeChanged, when set, is told which users' episode lists changed
	// outside their own actions (a transcript's swear count), so their
	// clients sync.
	EpisodeChanged func(users ...int64)
	// TranscriptSaved, when set, is told when an episode's transcript is
	// stored (renders with word spans may need making again).
	TranscriptSaved func(episodeID int64)
	// EpisodeEvent, when set, is told each time a piece of an episode is
	// stored (events.What* names), so players open on it refetch that piece.
	EpisodeEvent func(episodeID int64, what string)
}

func (s *Store) episodeEvent(episodeID int64, what string) {
	if s.EpisodeEvent != nil {
		s.EpisodeEvent(episodeID, what)
	}
}

// chapterWhat is the episode event for chapters from a source: sponsor
// reads change skips ("ads"), the rest are chapters.
func chapterWhat(source string) string {
	if source == ChapterSourceSponsor {
		return "ads"
	}
	return "chapters"
}

// Open opens (creating if needed) the database at path and applies migrations.
// masterKey must be 32 bytes; it encrypts the URLs and keys stored at rest.
func Open(path string, masterKey []byte) (*Store, error) {
	if len(masterKey) != 32 {
		return nil, fmt.Errorf("store: master key must be 32 bytes, got %d", len(masterKey))
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, err
	}
	box, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if strings.Contains(path, ":memory:") || strings.Contains(path, "mode=memory") {
		db.SetMaxOpenConns(1) // an in-memory database lives in one connection
	}
	s := &Store{db: db, box: box, Now: time.Now}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) now() int64 { return s.Now().UnixMilli() }

// ErrNewerSchema: the database is from a newer Phon than this binary.
var ErrNewerSchema = errors.New("database schema is newer than this version of Phon")

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	// A database a newer Phon already migrated: this older binary doesn't
	// know its schema and could damage it. Refuse to start; restore a
	// backup taken before the upgrade, or run the newer version.
	known := map[string]bool{}
	for _, n := range names {
		known[n] = true
	}
	rows, err := s.db.Query(`SELECT name FROM schema_migrations ORDER BY name`)
	if err != nil {
		return err
	}
	var unknown []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil && !known[n] {
			unknown = append(unknown, n)
		}
	}
	rows.Close()
	if len(unknown) > 0 {
		return fmt.Errorf("%w: the database was upgraded by a newer Phon (migrations %s); run that version or restore a backup from before the upgrade", ErrNewerSchema, strings.Join(unknown, ", "))
	}
	for _, name := range names {
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM schema_migrations WHERE name = ?`, name).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		err = s.tx(func(tx *sql.Tx) error {
			if _, err := tx.Exec(string(body)); err != nil {
				return err
			}
			_, err := tx.Exec(`INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`, name, s.now())
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return nil
}

// tx runs fn in a write transaction.
func (s *Store) tx(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// seal encrypts a value for an *_enc column.
func (s *Store) seal(plain string) []byte {
	nonce := make([]byte, s.box.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	return s.box.Seal(nonce, nonce, []byte(plain), nil)
}

func (s *Store) open(sealed []byte) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	n := s.box.NonceSize()
	if len(sealed) < n {
		return "", errors.New("store: sealed value too short")
	}
	plain, err := s.box.Open(nil, sealed[:n], sealed[n:], nil)
	if err != nil {
		return "", fmt.Errorf("store: cannot decrypt (wrong master key?): %w", err)
	}
	return string(plain), nil
}

// FeedKey identifies a feed URL: the hash of its normalised form, so the same
// feed added twice is one show and the URL itself never has to be compared.
func FeedKey(feedURL string) string {
	return HashKey(normalizeURL(feedURL))
}

// HashKey is the hex SHA-256 of s.
func HashKey(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func normalizeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	return u.String()
}

// looksPrivate reports whether a feed URL appears to carry a credential.
func looksPrivate(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if u.User != nil {
		return true
	}
	for k := range u.Query() {
		switch strings.ToLower(k) {
		case "token", "auth", "key", "api_key", "apikey", "secret", "password", "sig", "signature", "t", "u", "uid", "member", "code":
			return true
		}
	}
	return hasPathToken(u)
}

// hasCredentials is the strict part of looksPrivate: userinfo or a token-like
// query parameter. Used when a public feed moves, where a random-looking path
// (a host's feed id) must not turn it private.
func hasCredentials(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if u.User != nil {
		return true
	}
	for k := range u.Query() {
		switch strings.ToLower(k) {
		case "token", "auth", "key", "api_key", "apikey", "secret", "password", "sig", "signature":
			return true
		}
	}
	return false
}

func hasPathToken(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	for _, h := range privateHosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	// A personal token in the path: a long segment that reads as random
	// (letters with digits, or mixed case), not as a word or a number.
	for _, seg := range strings.Split(u.Path, "/") {
		if i := strings.LastIndexByte(seg, '.'); i > 0 {
			seg = seg[:i]
		}
		if len(seg) < 10 || strings.ContainsAny(seg, "-_ .") {
			continue
		}
		var lower, upper, digit bool
		for _, c := range seg {
			switch {
			case c >= 'a' && c <= 'z':
				lower = true
			case c >= 'A' && c <= 'Z':
				upper = true
			case c >= '0' && c <= '9':
				digit = true
			}
		}
		if (digit && (lower || upper)) || (lower && upper && len(seg) >= 16) {
			return true
		}
	}
	return false
}

// Hosts that only serve paid, per-member feeds.
var privateHosts = []string{"passport.online", "supportingcast.fm", "supercast.com", "supercast.tech", "memberfulcontent.com", "patreon.com", "patreonusercontent.com"}

func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// GetKV and SetKV keep small durable values such as the Podping cursor.
func (s *Store) GetKV(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (s *Store) SetKV(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// LooksPrivate reports whether a feed URL seems to carry a personal token.
func LooksPrivate(feedURL string) bool { return looksPrivate(feedURL) }

// GetSecretKV and SetSecretKV keep a small secret in kv, sealed with the
// master key (the push relay's credentials). "" = not set.
func (s *Store) GetSecretKV(key string) (string, error) {
	v, err := s.GetKV(key)
	if err != nil || v == "" {
		return "", err
	}
	b, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return "", err
	}
	return s.open(b)
}

func (s *Store) SetSecretKV(key, value string) error {
	if value == "" {
		_, err := s.db.Exec(`DELETE FROM kv WHERE key = ?`, key)
		return err
	}
	return s.SetKV(key, base64.StdEncoding.EncodeToString(s.seal(value)))
}

// BackupTo writes a consistent copy of the database to path (VACUUM INTO:
// safe while the server runs). path must not exist yet.
func (s *Store) BackupTo(path string) error {
	_, err := s.db.Exec(`VACUUM INTO ?`, path)
	return err
}

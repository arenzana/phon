// SPDX-License-Identifier: AGPL-3.0-or-later

// Package auth implements passkey-only sign-in for Phon: WebAuthn
// registration and usernameless login with discoverable credentials,
// invite-only sign-up, cookie sessions and the HTTP endpoints under
// /api/auth/.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	// CookieName is the session cookie. OldCookieName is its name before
	// the Phon rename: still read (so nobody is signed out), replaced by
	// CookieName at the next refresh, and cleared with it.
	CookieName    = "phon_session"
	OldCookieName = "wilco_session"

	defaultSessionTTL = 90 * 24 * time.Hour
	defaultInviteTTL  = 7 * 24 * time.Hour
	sessionRefresh    = 24 * time.Hour // sliding expiry is extended at most this often
	ceremonyTTL       = 5 * time.Minute
	maxCeremonies     = 4096
	maxBodyBytes      = 128 << 10
	maxNameRunes      = 64
	defaultPasskey    = "Passkey"
)

// Config configures a Service. Nothing about the host is hardcoded: the
// RPID and origins come from PHON_ORIGIN, PHON_RP_ID and
// PHON_RELATED_ORIGINS (docs/SELF-HOSTING.md, "Moving to a new domain").
type Config struct {
	// RPID is the WebAuthn relying party id: the host name (no scheme or
	// port) that passkeys are bound to. Changing it orphans every passkey.
	RPID string
	// RPDisplayName is shown by the authenticator. Default "Phon".
	RPDisplayName string
	// Origins are the exact origins (scheme://host[:port]) the app is served
	// from. Used both for WebAuthn origin verification and for rejecting
	// cross-site requests. At least one is required.
	Origins []string
	// SetupToken must be presented to register the very first user (who
	// becomes admin). If empty, first-user registration is refused.
	SetupToken string
	// InsecureCookies drops the Secure cookie attribute, for plain
	// http://localhost development only.
	InsecureCookies bool
	// SessionTTL is the sliding session lifetime. Default 90 days.
	SessionTTL time.Duration
	// InviteTTL is how long a new invite stays valid. Default 7 days.
	InviteTTL time.Duration
	// Logger receives details that are never sent to clients. Default
	// slog.Default(). Tokens, invite codes and credentials are never logged.
	Logger *slog.Logger
	// Now is the clock, for tests. Default time.Now.
	Now func() time.Time
}

// Service is the auth subsystem. Create one with New and share it.
type Service struct {
	cfg        Config
	store      Store
	wa         *webauthn.WebAuthn
	log        *slog.Logger
	now        func() time.Time
	origins    map[string]bool
	setupHash  [sha256.Size]byte
	ceremonies ceremonies
	// codeLimiter counts failed access-code sign-ins.
	codeLimiter failLimiter
	// linkLimiter counts Link a device codes made per account.
	linkLimiter failLimiter
	// beginLimiter counts sign-in ceremonies started per address: the
	// ceremony store is bounded, so a flood would push out real ones.
	beginLimiter failLimiter
}

// New validates cfg and returns a Service backed by store.
func New(cfg Config, store Store) (*Service, error) {
	if store == nil {
		return nil, errors.New("auth: nil store")
	}
	if cfg.RPID == "" {
		return nil, errors.New("auth: Config.RPID is required")
	}
	if len(cfg.Origins) == 0 {
		return nil, errors.New("auth: Config.Origins is required")
	}
	origins := make(map[string]bool, len(cfg.Origins))
	for _, o := range cfg.Origins {
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || o != u.Scheme+"://"+u.Host {
			return nil, fmt.Errorf("auth: origin %q must be scheme://host[:port] with no path", o)
		}
		origins[o] = true
	}
	if cfg.RPDisplayName == "" {
		cfg.RPDisplayName = "Phon"
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = defaultSessionTTL
	}
	if cfg.InviteTTL <= 0 {
		cfg.InviteTTL = defaultInviteTTL
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	timeout := webauthn.TimeoutConfig{Enforce: true, Timeout: ceremonyTTL, TimeoutUVD: ceremonyTTL}
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          cfg.RPID,
		RPDisplayName: cfg.RPDisplayName,
		RPOrigins:     cfg.Origins,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationPreferred,
		},
		Timeouts: webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	})
	if err != nil {
		return nil, fmt.Errorf("auth: webauthn config: %w", err)
	}
	return &Service{
		cfg:        cfg,
		store:      store,
		wa:         wa,
		log:        cfg.Logger,
		now:        cfg.Now,
		origins:    origins,
		setupHash:  sha256.Sum256([]byte(cfg.SetupToken)),
		ceremonies: ceremonies{m: make(map[string]*ceremony)},
	}, nil
}

// setupTokenOK compares in constant time (hashing first hides the length).
func (s *Service) setupTokenOK(token string) bool {
	if s.cfg.SetupToken == "" || token == "" {
		return false
	}
	h := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(h[:], s.setupHash[:]) == 1
}

// CreateInvite makes a single-use invite on behalf of the admin createdBy
// and returns its code, which is shown once and cannot be recovered.
func (s *Service) CreateInvite(ctx context.Context, createdBy int64) (code string, inv Invite, err error) {
	code = randomToken(24)
	now := s.now()
	inv, err = s.store.CreateInvite(ctx, Invite{
		CodeHash:  hashToken(code),
		CreatedBy: createdBy,
		CreatedAt: now,
		ExpiresAt: now.Add(s.cfg.InviteTTL),
	})
	if err != nil {
		return "", Invite{}, err
	}
	return code, inv, nil
}

// PurgeExpired deletes expired sessions and ceremony state. Call it
// periodically (hourly is plenty); correctness does not depend on it.
func (s *Service) PurgeExpired(ctx context.Context) error {
	s.ceremonies.sweep(s.now())
	_, err := s.store.DeleteExpiredSessions(ctx, s.now())
	return err
}

// randomToken returns n random bytes as unpadded base64url.
func randomToken(n int) string {
	return base64.RawURLEncoding.EncodeToString(randomBytes(n))
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b) // never fails (crypto/rand panics instead)
	return b
}

// hashToken is how session tokens and invite codes are stored and looked up.
func hashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// cleanName validates a display name (user or passkey).
func cleanName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	n := 0
	for _, r := range name {
		n++
		if r < 0x20 || r == 0x7f || r == '\uFFFD' {
			return "", false
		}
	}
	return name, n >= 1 && n <= maxNameRunes
}

// waUser adapts a User and its credentials to go-webauthn.
type waUser struct {
	handle []byte
	name   string
	creds  []webauthn.Credential
}

func (u *waUser) WebAuthnID() []byte                         { return u.handle }
func (u *waUser) WebAuthnName() string                       { return u.name }
func (u *waUser) WebAuthnDisplayName() string                { return u.name }
func (u *waUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// Ceremony state: the WebAuthn SessionData between begin and finish, kept in
// memory. A restart loses in-flight ceremonies, which only means the user
// retries.

type ceremonyKind int

const (
	ceremonyRegisterFirst ceremonyKind = iota + 1
	ceremonyRegisterInvite
	ceremonyLogin
	ceremonyAddPasskey
	ceremonyRegisterCode // registration that an unbound access code allows
)

type ceremony struct {
	kind       ceremonyKind
	session    webauthn.SessionData
	expires    time.Time
	name       string // account name shown by the authenticator
	label      string // ceremonyAddPasskey: name of the new passkey
	handle     []byte // user handle the passkey is created for
	inviteHash string // ceremonyRegisterInvite
	codeHash   string // ceremonyRegisterCode
	userID     int64  // ceremonyAddPasskey
}

type ceremonies struct {
	mu sync.Mutex
	m  map[string]*ceremony
}

// put stores c under a fresh random id. When full, expired entries are
// dropped, then the oldest: a flood of begin requests can then only
// displace ceremonies, never grow memory or lock new ones out.
func (cs *ceremonies) put(c *ceremony, now time.Time) string {
	c.expires = now.Add(ceremonyTTL)
	id := randomToken(24)
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if len(cs.m) >= maxCeremonies/2 {
		cs.sweepLocked(now)
	}
	for len(cs.m) >= maxCeremonies {
		var oldest string
		for k, v := range cs.m {
			if oldest == "" || v.expires.Before(cs.m[oldest].expires) {
				oldest = k
			}
		}
		delete(cs.m, oldest)
	}
	cs.m[id] = c
	return id
}

// take removes and returns the ceremony: every id is usable once, whether or
// not the finish succeeds. It returns nil when unknown, expired or of
// another kind.
func (cs *ceremonies) take(id string, now time.Time, kinds ...ceremonyKind) *ceremony {
	if id == "" {
		return nil
	}
	cs.mu.Lock()
	c := cs.m[id]
	delete(cs.m, id)
	cs.mu.Unlock()
	if c == nil || !now.Before(c.expires) {
		return nil
	}
	for _, k := range kinds {
		if c.kind == k {
			return c
		}
	}
	return nil
}

func (cs *ceremonies) sweep(now time.Time) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.sweepLocked(now)
}

func (cs *ceremonies) sweepLocked(now time.Time) {
	for k, v := range cs.m {
		if !now.Before(v.expires) {
			delete(cs.m, k)
		}
	}
}

func (cs *ceremonies) len() int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return len(cs.m)
}

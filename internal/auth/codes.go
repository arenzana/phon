// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Access codes: a narrow, revocable way in for people who cannot be handed a
// passkey (Apple's App Review). An admin creates a code for one account; the
// person signs in with the account name and the code. See docs/api.md.

const (
	accessCodeBytes = 24 // 192 bits, 32 base64url characters
	maxUABytes      = 200

	// Failed access-code sign-ins allowed per window, per client address and
	// per account name. Successful ones are not counted.
	codeFailWindow  = 15 * time.Minute
	codeFailsPerIP  = 10
	codeFailsPerKey = 10
	maxLimiterKeys  = 8192
)

const msgTooMany = "too many attempts, try again later"

// CreateAccessCode makes a code for the existing account userID, or (userID
// 0) for a new account called name that the code's first use creates. The
// code is returned once and cannot be recovered. expiresAt zero = never.
func (s *Service) CreateAccessCode(r *http.Request, createdBy, userID int64, name, label string, expiresAt time.Time) (string, AccessCode, error) {
	code := randomToken(accessCodeBytes)
	c, err := s.store.CreateAccessCode(r.Context(), AccessCode{
		CodeHash:    hashToken(code),
		UserID:      userID,
		AccountName: name,
		Label:       label,
		CreatedBy:   createdBy,
		CreatedAt:   s.now(),
		ExpiresAt:   expiresAt,
	})
	if err != nil {
		return "", AccessCode{}, err
	}
	return code, c, nil
}

// usable reports whether the code can be used at now.
func (c AccessCode) usable(now time.Time) bool {
	return c.RevokedAt.IsZero() && (c.ExpiresAt.IsZero() || c.ExpiresAt.After(now))
}

// sameName compares account names the way people type them: surrounding
// space and case do not matter. Hashing first keeps the comparison constant
// time whatever the lengths.
func sameName(a, b string) bool {
	ha := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(a))))
	hb := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(b))))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func userAgent(r *http.Request) string {
	ua := r.UserAgent()
	if len(ua) > maxUABytes {
		ua = ua[:maxUABytes]
	}
	return ua
}

func (s *Service) handleCodeLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Code     string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ip := clientIP(r)
	if len(req.Username) > 256 { // the limiter keeps this as a key
		writeError(w, http.StatusUnauthorized, msgLoginFailed)
		return
	}
	nameKey := "name:" + strings.ToLower(strings.TrimSpace(req.Username))
	now := s.now()
	if !s.codeLimiter.allow(now, "ip:"+ip, codeFailsPerIP) || !s.codeLimiter.allow(now, nameKey, codeFailsPerKey) {
		s.log.Warn("auth: access code sign-in rate limited", "ip", ip)
		writeError(w, http.StatusTooManyRequests, msgTooMany)
		return
	}
	fail := func(reason string) {
		s.codeLimiter.fail(now, "ip:"+ip)
		s.codeLimiter.fail(now, nameKey)
		s.log.Warn("auth: access code sign-in refused", "reason", reason, "ip", ip)
		writeError(w, http.StatusUnauthorized, msgLoginFailed)
	}
	code := strings.TrimSpace(req.Code)
	if code == "" || strings.TrimSpace(req.Username) == "" {
		fail("missing name or code")
		return
	}
	hash := hashToken(code)
	c, err := s.store.AccessCodeByHash(r.Context(), hash)
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.internalError(w, "access code lookup", err)
		return
	}
	switch {
	case err != nil || subtle.ConstantTimeCompare([]byte(c.CodeHash), []byte(hash)) != 1:
		fail("unknown code")
		return
	case !c.usable(now):
		fail("code revoked or expired")
		return
	case !sameName(req.Username, c.AccountName):
		fail("name does not match the code")
		return
	}

	var u User
	if c.UserID != 0 {
		if u, err = s.store.UserByID(r.Context(), c.UserID); err != nil {
			if errors.Is(err, ErrNotFound) {
				fail("account gone")
				return
			}
			s.internalError(w, "access code user", err)
			return
		}
		if err := s.store.TouchAccessCode(r.Context(), c.ID, now, userAgent(r)); err != nil {
			s.log.Error("auth: record access code use", "err", err)
		}
	} else {
		u, err = s.store.CreateCodeUser(r.Context(), hash, now, userAgent(r),
			User{Name: c.AccountName, Handle: randomBytes(32), CreatedAt: now}, nil)
		if errors.Is(err, ErrAccessCodeInvalid) {
			fail("code lost a race")
			return
		}
		if err != nil {
			s.internalError(w, "create code user", err)
			return
		}
		s.log.Info("auth: user created by access code", "user", u.ID, "code", c.ID)
	}
	if err := s.startSession(w, r, u, "access_code"); err != nil {
		s.internalError(w, "create session", err)
		return
	}
	s.log.Info("auth: signed in with an access code", "user", u.ID, "code", c.ID)
	writeJSON(w, http.StatusOK, userResponse(u))
}

// Admin endpoints

type accessCodeJSON struct {
	ID          int64      `json:"id"`
	UserID      *int64     `json:"user_id"`
	AccountName string     `json:"account_name"`
	Label       string     `json:"label"`
	CreatedBy   *int64     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   *time.Time `json:"expires_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	LastUsedUA  string     `json:"last_used_ua"`
	Uses        int64      `json:"uses"`
	// Status: active | expired | revoked | pending (the account does not
	// exist yet; the first sign-in creates it).
	Status string `json:"status"`
}

func optTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

func optID(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

func (s *Service) accessCodeResponse(c AccessCode) accessCodeJSON {
	j := accessCodeJSON{
		ID: c.ID, UserID: optID(c.UserID), AccountName: c.AccountName, Label: c.Label,
		CreatedBy: optID(c.CreatedBy), CreatedAt: c.CreatedAt.UTC(), ExpiresAt: optTime(c.ExpiresAt),
		RevokedAt: optTime(c.RevokedAt), LastUsedAt: optTime(c.LastUsedAt), LastUsedUA: c.LastUsedUA, Uses: c.Uses,
	}
	now := s.now()
	switch {
	case !c.RevokedAt.IsZero():
		j.Status = "revoked"
	case !c.ExpiresAt.IsZero() && !c.ExpiresAt.After(now):
		j.Status = "expired"
	case c.UserID == 0:
		j.Status = "pending"
	default:
		j.Status = "active"
	}
	return j
}

func (s *Service) handleAccessCodeCreate(w http.ResponseWriter, r *http.Request) {
	admin, _ := UserFrom(r.Context())
	var req struct {
		UserID        int64  `json:"user_id"`
		Name          string `json:"name"`
		Label         string `json:"label"`
		ExpiresInDays int    `json:"expires_in_days"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	var name string
	switch {
	case req.UserID > 0 && req.Name == "":
	case req.UserID == 0 && req.Name != "":
		var ok bool
		if name, ok = cleanName(req.Name); !ok {
			writeError(w, http.StatusBadRequest, "name must be 1 to 64 characters")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "give either user_id or name")
		return
	}
	label := strings.TrimSpace(req.Label)
	if len([]rune(label)) > 80 {
		writeError(w, http.StatusBadRequest, "label must be at most 80 characters")
		return
	}
	if req.ExpiresInDays < 0 || req.ExpiresInDays > 3650 {
		writeError(w, http.StatusBadRequest, "expires_in_days must be 0 (never) to 3650")
		return
	}
	var expires time.Time
	if req.ExpiresInDays > 0 {
		expires = s.now().Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour)
	}
	code, c, err := s.CreateAccessCode(r, admin.ID, req.UserID, name, label, expires)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such user")
		return
	}
	if err != nil {
		s.internalError(w, "create access code", err)
		return
	}
	s.log.Info("auth: access code created", "by", admin.ID, "code", c.ID, "user", c.UserID)
	writeJSON(w, http.StatusCreated, map[string]any{"code": code, "access_code": s.accessCodeResponse(c)})
}

func (s *Service) handleAccessCodeList(w http.ResponseWriter, r *http.Request) {
	codes, err := s.store.ListAccessCodes(r.Context())
	if err != nil {
		s.internalError(w, "list access codes", err)
		return
	}
	out := make([]accessCodeJSON, 0, len(codes))
	for _, c := range codes {
		out = append(out, s.accessCodeResponse(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_codes": out})
}

func (s *Service) handleAccessCodeRevoke(w http.ResponseWriter, r *http.Request) {
	admin, _ := UserFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	switch err := s.store.RevokeAccessCode(r.Context(), id, s.now()); {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case err != nil:
		s.internalError(w, "revoke access code", err)
	default:
		s.log.Info("auth: access code revoked", "by", admin.ID, "code", id)
		w.WriteHeader(http.StatusNoContent)
	}
}

// Rate limiting

// failLimiter counts failures per key in a sliding window, in memory. A
// restart forgets them, which is fine for its purpose (slowing guessing of
// 192-bit codes is belt and braces; the real point is to keep a buggy or
// hostile client from hammering the endpoint).
type failLimiter struct {
	mu sync.Mutex
	m  map[string][]time.Time
}

func (l *failLimiter) prune(now time.Time, key string) []time.Time {
	ts := l.m[key]
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= codeFailWindow {
		i++
	}
	ts = ts[i:]
	if len(ts) == 0 {
		delete(l.m, key)
	} else {
		l.m[key] = ts
	}
	return ts
}

func (l *failLimiter) allow(now time.Time, key string, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		return true
	}
	return len(l.prune(now, key)) < max
}

func (l *failLimiter) fail(now time.Time, key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = make(map[string][]time.Time)
	}
	if len(l.m) >= maxLimiterKeys {
		for k := range l.m {
			l.prune(now, k)
		}
		for k := range l.m { // still full: forget arbitrary keys
			if len(l.m) < maxLimiterKeys {
				break
			}
			delete(l.m, k)
		}
	}
	l.m[key] = append(l.prune(now, key), now)
}

// trustedProxies are the peers whose X-Real-IP / X-Forwarded-For is
// believed (PHON_TRUSTED_PROXIES). The default trusts loopback and Docker's
// bridge networks, where a reverse proxy on the same host connects from.
var trustedProxies = DefaultTrustedProxies()

// DefaultTrustedProxies: loopback and Docker's default bridge range.
func DefaultTrustedProxies() []netip.Prefix {
	return []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128"), netip.MustParsePrefix("172.16.0.0/12")}
}

// ParseTrustedProxies reads a comma-separated list of CIDR prefixes or
// addresses ("" = the default; "none" = trust no proxy).
func ParseTrustedProxies(v string) ([]netip.Prefix, error) {
	v = strings.TrimSpace(v)
	switch v {
	case "":
		return DefaultTrustedProxies(), nil
	case "none":
		return nil, nil
	}
	var out []netip.Prefix
	for _, f := range strings.Split(v, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if !strings.Contains(f, "/") {
			a, err := netip.ParseAddr(f)
			if err != nil {
				return nil, fmt.Errorf("PHON_TRUSTED_PROXIES: %q is not an address or CIDR prefix", f)
			}
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(f)
		if err != nil {
			return nil, fmt.Errorf("PHON_TRUSTED_PROXIES: %q is not an address or CIDR prefix", f)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// SetTrustedProxies sets the proxies clientIP believes (at start-up).
func SetTrustedProxies(p []netip.Prefix) { trustedProxies = p }

func trusted(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range trustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// clientIP is the caller's address for rate limits: an IPv6 address is cut
// to its /64, which one host or home network gets whole.
func clientIP(r *http.Request) string {
	ip := rawClientIP(r)
	if a, err := netip.ParseAddr(ip); err == nil && a.Is6() && !a.Is4In6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return ip
}

func rawClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !trusted(addr) {
		return host
	}
	if v := strings.TrimSpace(r.Header.Get("X-Real-IP")); v != "" {
		return v
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		parts := strings.Split(v, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	return host
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Devices (docs/api.md, "Devices"): a code is redeemed for a device key, a
// sign-in that lasts until it is revoked. Codes are an invite (a new
// account), an access code, a "Link a device" code the person makes on a
// device that is already signed in, or a recovery code an admin makes for
// an existing account. Passkeys keep working alongside.

const (
	linkCodeTTL     = 10 * time.Minute
	recoveryCodeTTL = 7 * 24 * time.Hour
	deviceCookieAge = 400 * 24 * time.Hour // the most browsers keep a cookie
	deviceKeyPrefix = "phon_dk_"           // keys issued before the rename start wilco_dk_ and still work (only the hash is stored)
	shortCodeLen    = 10                   // recovery codes: Crockford base32, 50 bits
	crockford       = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	// Link a device codes (design canvas Devices): 6 characters with
	// nothing that reads two ways (no 0 O 1 I L U), shown "K7Q 2MX". 30^6
	// is about 7.3e8; with one live code per account, 10 minutes of life,
	// single use and the redemption limits below, guessing one is hopeless.
	linkCodeLen   = 6
	linkAlphabet  = "23456789ABCDEFGHJKMNPQRSTVWXYZ"
	linkCodesMade = 10 // Link a device codes one account may make per window
)

// deviceNever is the expiry stored for device keys.
var deviceNever = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// newLinkCode is a Link a device code: "K7Q 2MX". Rejection sampling
// keeps every character equally likely.
func newLinkCode() string {
	var sb strings.Builder
	b := make([]byte, 1)
	for n := 0; n < linkCodeLen; {
		rand.Read(b)
		if int(b[0]) >= 256/len(linkAlphabet)*len(linkAlphabet) {
			continue
		}
		if n == linkCodeLen/2 {
			sb.WriteByte(' ')
		}
		sb.WriteByte(linkAlphabet[int(b[0])%len(linkAlphabet)])
		n++
	}
	return sb.String()
}

// newShortCode is a one-time recovery code: "7KQ2M-X9FHD".
func newShortCode() string {
	b := make([]byte, shortCodeLen)
	rand.Read(b)
	var sb strings.Builder
	for i, c := range b {
		if i == shortCodeLen/2 {
			sb.WriteByte('-')
		}
		sb.WriteByte(crockford[int(c)%len(crockford)])
	}
	return sb.String()
}

// normalizeShortCode undoes typing variations: case, spaces, dashes and
// the letters Crockford's alphabet leaves out (O for 0, I and L for 1).
func normalizeShortCode(code string) string {
	var sb strings.Builder
	for _, r := range strings.ToUpper(code) {
		switch {
		case r == ' ' || r == '-':
		case r == 'O':
			sb.WriteByte('0')
		case r == 'I' || r == 'L':
			sb.WriteByte('1')
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

type deviceJSON struct {
	ID         int64      `json:"id"`
	Kind       string     `json:"kind"` // device | browser
	Name       string     `json:"name"`
	Via        string     `json:"via"`
	UserAgent  string     `json:"user_agent"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Current    bool       `json:"current"`
}

func deviceResponse(sess Session, current bool) deviceJSON {
	return deviceJSON{ID: sess.ID, Kind: sess.Kind, Name: sess.Name, Via: sess.Via, UserAgent: sess.UserAgent,
		CreatedAt: sess.CreatedAt.UTC(), LastUsedAt: optTime(sess.LastSeenAt), Current: current}
}

// handleDeviceRedeem: POST /api/auth/device.
func (s *Service) handleDeviceRedeem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code       string `json:"code"`
		Username   string `json:"username"`    // access codes: the account's name
		Name       string `json:"name"`        // invites: the new account's name
		DeviceName string `json:"device_name"` // "Ana's iPhone"
		Cookie     bool   `json:"cookie"`      // a browser: set the cookie, do not return the key
	}
	if !readJSON(w, r, &req) {
		return
	}
	ip := clientIP(r)
	now := s.now()
	// Failures count per address (an IPv6 /64 counts as one). A server-wide
	// count was dropped: a stranger could use it to block every account's
	// codes. Per account: one live link code, ten made per window, ten
	// minutes of life (handleDeviceLink, CreateDeviceCode).
	if !s.codeLimiter.allow(now, "ip:"+ip, codeFailsPerIP) {
		s.log.Warn("auth: code redemption rate limited", "ip", ip)
		writeError(w, http.StatusTooManyRequests, msgTooMany)
		return
	}
	fail := func(reason string) {
		s.codeLimiter.fail(now, "ip:"+ip)
		s.log.Warn("auth: code redemption refused", "reason", reason, "ip", ip)
		writeError(w, http.StatusUnauthorized, msgLoginFailed)
	}
	deviceName := ""
	if strings.TrimSpace(req.DeviceName) != "" {
		var ok bool
		if deviceName, ok = cleanName(req.DeviceName); !ok {
			writeError(w, http.StatusBadRequest, "device_name must be 1 to 64 characters")
			return
		}
	}
	code := strings.TrimSpace(req.Code)
	if code == "" {
		fail("missing code")
		return
	}

	var u User
	var via string
	ctx := r.Context()
	if dc, err := s.store.ConsumeDeviceCode(ctx, hashToken(normalizeShortCode(code)), now); err == nil {
		if u, err = s.store.UserByID(ctx, dc.UserID); err != nil {
			fail("account gone")
			return
		}
		via = dc.Kind
	} else if !errors.Is(err, ErrAccessCodeInvalid) {
		s.internalError(w, "device code", err)
		return
	} else if inv, err := s.store.InviteByHash(ctx, hashToken(code)); err == nil {
		if inv.Used() || !inv.ExpiresAt.After(now) {
			fail("invite used or expired")
			return
		}
		name, ok := cleanName(req.Name)
		if !ok {
			writeError(w, http.StatusBadRequest, "name must be 1 to 64 characters")
			return
		}
		u, err = s.store.CreateInvitedUser(ctx, hashToken(code), now, User{Name: name, Handle: randomBytes(32), CreatedAt: now}, nil)
		if errors.Is(err, ErrInviteInvalid) {
			fail("invite lost a race")
			return
		}
		if err != nil {
			s.internalError(w, "create invited user", err)
			return
		}
		s.log.Info("auth: user created by invite with a device key", "user", u.ID, "invite", inv.ID)
		via = "invite"
	} else if !errors.Is(err, ErrNotFound) {
		s.internalError(w, "invite lookup", err)
		return
	} else {
		var reason string
		if u, reason = s.redeemAccessCode(w, r, code, req.Username, now); reason != "" {
			if reason != "error" {
				fail(reason)
			}
			return
		}
		via = "access_code"
	}

	token := deviceKeyPrefix + randomToken(32)
	sess := Session{TokenHash: hashToken(token), UserID: u.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: deviceNever,
		Kind: KindDevice, Name: deviceName, Via: via, UserAgent: userAgent(r)}
	if err := s.store.CreateSession(ctx, sess); err != nil {
		s.internalError(w, "create device key", err)
		return
	}
	s.log.Info("auth: device key issued", "user", u.ID, "via", via)
	out := userResponse(u)
	if req.Cookie {
		if v := SessionCookie(r); v != "" {
			s.store.DeleteSession(ctx, hashToken(v))
		}
		s.setCookieAge(w, token, deviceCookieAge)
	} else {
		out["device_key"] = token
	}
	// Read it back for its id.
	if got, _, err := s.store.SessionUser(ctx, sess.TokenHash); err == nil {
		out["device"] = deviceResponse(got, true)
	}
	writeJSON(w, http.StatusOK, out)
}

// redeemAccessCode checks an access code and its account name, creating the
// account on a code's first use. reason is "" on success, "error" when the
// response was already written, else why it failed.
func (s *Service) redeemAccessCode(w http.ResponseWriter, r *http.Request, code, username string, now time.Time) (User, string) {
	hash := hashToken(code)
	c, err := s.store.AccessCodeByHash(r.Context(), hash)
	switch {
	case errors.Is(err, ErrNotFound):
		return User{}, "unknown code"
	case err != nil:
		s.internalError(w, "access code lookup", err)
		return User{}, "error"
	case !c.usable(now):
		return User{}, "code revoked or expired"
	case strings.TrimSpace(username) == "" || !sameName(username, c.AccountName):
		return User{}, "name does not match the code"
	}
	if c.UserID != 0 {
		u, err := s.store.UserByID(r.Context(), c.UserID)
		if err != nil {
			return User{}, "account gone"
		}
		if err := s.store.TouchAccessCode(r.Context(), c.ID, now, userAgent(r)); err != nil {
			s.log.Error("auth: record access code use", "err", err)
		}
		return u, ""
	}
	u, err := s.store.CreateCodeUser(r.Context(), hash, now, userAgent(r),
		User{Name: c.AccountName, Handle: randomBytes(32), CreatedAt: now}, nil)
	if errors.Is(err, ErrAccessCodeInvalid) {
		return User{}, "code lost a race"
	}
	if err != nil {
		s.internalError(w, "create code user", err)
		return User{}, "error"
	}
	return u, ""
}

// handleDeviceList: GET /api/auth/devices, the caller's signed-in devices
// and browsers.
func (s *Service) handleDeviceList(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	all, err := s.store.UserSessions(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, "list devices", err)
		return
	}
	tok, _ := requestToken(r)
	cur := hashToken(tok)
	now := s.now()
	out := make([]deviceJSON, 0, len(all))
	for _, sess := range all {
		if now.Before(sess.ExpiresAt) {
			out = append(out, deviceResponse(sess, sess.TokenHash == cur))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

func deviceID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "not found")
		return 0, false
	}
	return id, true
}

// handleDeviceRename: PATCH /api/auth/devices/{id}.
func (s *Service) handleDeviceRename(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	id, ok := deviceID(w, r)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name, ok := cleanName(req.Name)
	if !ok {
		writeError(w, http.StatusBadRequest, "name must be 1 to 64 characters")
		return
	}
	switch err := s.store.RenameUserSession(r.Context(), u.ID, id, name); {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case err != nil:
		s.internalError(w, "rename device", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleDeviceRevoke: DELETE /api/auth/devices/{id}. Revoking the device
// the request comes from signs it out.
func (s *Service) handleDeviceRevoke(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	id, ok := deviceID(w, r)
	if !ok {
		return
	}
	hash, err := s.store.DeleteUserSession(r.Context(), u.ID, id)
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
		return
	case err != nil:
		s.internalError(w, "revoke device", err)
		return
	}
	if tok, bearer := requestToken(r); !bearer && hashToken(tok) == hash {
		s.clearCookie(w)
	}
	s.log.Info("auth: device revoked", "user", u.ID, "device", id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) issueDeviceCode(w http.ResponseWriter, r *http.Request, kind string, userID, by int64, ttl time.Duration) {
	code := newShortCode()
	now := s.now()
	if kind == KindLink {
		code = newLinkCode() // the store ends the account's last link code
	}
	c, err := s.store.CreateDeviceCode(r.Context(), DeviceCode{CodeHash: hashToken(normalizeShortCode(code)), Kind: kind,
		UserID: userID, CreatedBy: by, CreatedAt: now, ExpiresAt: now.Add(ttl)})
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such user")
		return
	}
	if err != nil {
		s.internalError(w, "create device code", err)
		return
	}
	s.log.Info("auth: device code created", "kind", kind, "user", userID, "by", by)
	writeJSON(w, http.StatusCreated, map[string]any{"code": code, "kind": kind, "expires_at": c.ExpiresAt.UTC()})
}

// handleDeviceLink: POST /api/auth/devices/link, a one-time code that signs
// another device in to the caller's account.
func (s *Service) handleDeviceLink(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	key := "linkmade:" + strconv.FormatInt(u.ID, 10)
	if !s.linkLimiter.allow(s.now(), key, linkCodesMade) {
		writeError(w, http.StatusTooManyRequests, msgTooMany)
		return
	}
	s.linkLimiter.fail(s.now(), key) // counts codes made, not failures
	s.issueDeviceCode(w, r, KindLink, u.ID, u.ID, linkCodeTTL)
}

// handleRecoveryCode: POST /api/auth/recovery-codes (admins), a one-time
// code for someone who lost every device.
func (s *Service) handleRecoveryCode(w http.ResponseWriter, r *http.Request) {
	admin, _ := UserFrom(r.Context())
	var req struct {
		UserID int64 `json:"user_id"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.UserID <= 0 {
		writeError(w, http.StatusBadRequest, "user_id is required")
		return
	}
	s.issueDeviceCode(w, r, KindRecovery, req.UserID, admin.ID, recoveryCodeTTL)
}

// IssueRecoveryCode makes a recovery code outside HTTP, for the server's
// command line (`phon auth recovery-code`): the way back in for someone with
// no device and no passkey that works, for example after the origin moves.
func IssueRecoveryCode(ctx context.Context, st Store, userID int64, now time.Time) (string, time.Time, error) {
	code := newShortCode()
	c, err := st.CreateDeviceCode(ctx, DeviceCode{CodeHash: hashToken(normalizeShortCode(code)), Kind: KindRecovery,
		UserID: userID, CreatedAt: now, ExpiresAt: now.Add(recoveryCodeTTL)})
	if err != nil {
		return "", time.Time{}, err
	}
	return code, c.ExpiresAt, nil
}

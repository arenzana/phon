// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Routes registers the JSON endpoints under /api/auth/ on mux.
func (s *Service) Routes(mux *http.ServeMux) {
	post := func(path string, h http.HandlerFunc) { mux.Handle("POST /api/auth/"+path, s.guard(h)) }

	post("register/begin", s.handleRegisterBegin)
	post("register/finish", s.handleRegisterFinish)
	post("login/begin", s.handleLoginBegin)
	post("login/finish", s.handleLoginFinish)
	post("logout", s.handleLogout)
	mux.Handle("GET /api/auth/me", s.Require(http.HandlerFunc(s.handleMe)))

	post("passkeys/begin", s.requireFunc(s.handlePasskeyBegin))
	post("passkeys/finish", s.requireFunc(s.handlePasskeyFinish))
	mux.Handle("GET /api/auth/passkeys", s.Require(http.HandlerFunc(s.handlePasskeyList)))
	mux.Handle("PATCH /api/auth/passkeys/{id}", s.guard(s.requireFunc(s.handlePasskeyRename)))
	mux.Handle("DELETE /api/auth/passkeys/{id}", s.guard(s.requireFunc(s.handlePasskeyDelete)))

	mux.Handle("POST /api/auth/invites", s.guard(s.RequireAdmin(http.HandlerFunc(s.handleInviteCreate))))
	mux.Handle("GET /api/auth/invites", s.RequireAdmin(http.HandlerFunc(s.handleInviteList)))

	post("code", s.handleCodeLogin)
	post("device", s.handleDeviceRedeem)
	mux.Handle("GET /api/auth/devices", s.Require(http.HandlerFunc(s.handleDeviceList)))
	mux.Handle("PATCH /api/auth/devices/{id}", s.guard(s.requireFunc(s.handleDeviceRename)))
	mux.Handle("DELETE /api/auth/devices/{id}", s.guard(s.requireFunc(s.handleDeviceRevoke)))
	post("devices/link", s.requireFunc(s.handleDeviceLink))
	mux.Handle("POST /api/auth/recovery-codes", s.guard(s.RequireAdmin(http.HandlerFunc(s.handleRecoveryCode))))
	mux.Handle("POST /api/auth/access-codes", s.guard(s.RequireAdmin(http.HandlerFunc(s.handleAccessCodeCreate))))
	mux.Handle("GET /api/auth/access-codes", s.RequireAdmin(http.HandlerFunc(s.handleAccessCodeList)))
	mux.Handle("DELETE /api/auth/access-codes/{id}", s.guard(s.RequireAdmin(http.HandlerFunc(s.handleAccessCodeRevoke))))
}

// Middleware

type ctxKey struct{}

// UserFrom returns the signed-in user that Require put in the context.
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(ctxKey{}).(User)
	return u, ok
}

// Require lets only signed-in requests through (401 JSON otherwise) and
// makes the user available through UserFrom.
func (s *Service) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := s.Authenticate(w, r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "not signed in")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
	})
}

// RequireAdmin is Require plus a 403 for users who are not admins.
func (s *Service) RequireAdmin(next http.Handler) http.Handler {
	return s.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, _ := UserFrom(r.Context()); !u.IsAdmin {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func (s *Service) requireFunc(h http.HandlerFunc) http.HandlerFunc {
	return s.Require(h).ServeHTTP
}

// Guard protects a state-changing handler against cross-site requests: an
// Origin header, when present, must be one of the configured origins, and
// the Content-Type must be application/json (which a cross-site form cannot
// send, and which makes a cross-site fetch need a CORS preflight). It also
// caps the request body. Routes applies it to every non-GET endpoint here;
// it is exported for the rest of the API to reuse.
func (s *Service) Guard(next http.Handler) http.Handler { return s.guard(next) }

func (s *Service) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && !s.origins[o] {
			s.log.Warn("auth: cross-site request rejected", "origin", o, "path", r.URL.Path)
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, "content type must be application/json")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		next.ServeHTTP(w, r)
	})
}

// Sessions

// Authenticate resolves the session cookie to a user without rejecting the
// request, for handlers where signing in is optional. It extends the
// session (and re-sends the cookie) when it was last extended over a day
// ago, and clears the cookie when the session is gone or expired.
//
// A device key (docs/api.md, "Devices") is sent as "Authorization: Bearer
// <key>" by the native app, or sits in the same cookie for a browser that
// redeemed a code. Device keys do not expire; their last use is recorded
// daily.
func (s *Service) Authenticate(w http.ResponseWriter, r *http.Request) (User, bool) {
	token, bearer := requestToken(r)
	if token == "" {
		return User{}, false
	}
	clear := func() {
		if !bearer {
			s.clearCookie(w)
		}
	}
	hash := hashToken(token)
	sess, u, err := s.store.SessionUser(r.Context(), hash)
	now := s.now()
	switch {
	case errors.Is(err, ErrNotFound):
		clear()
		return User{}, false
	case err != nil:
		s.log.Error("auth: session lookup", "err", err)
		return User{}, false
	case !now.Before(sess.ExpiresAt):
		if err := s.store.DeleteSession(r.Context(), hash); err != nil {
			s.log.Error("auth: delete expired session", "err", err)
		}
		clear()
		return User{}, false
	}
	if now.Sub(sess.LastSeenAt) >= sessionRefresh {
		expires := now.Add(s.cfg.SessionTTL)
		if sess.Kind == KindDevice {
			expires = deviceNever
		}
		if err := s.store.TouchSession(r.Context(), hash, now, expires); err != nil {
			s.log.Error("auth: extend session", "err", err)
		} else if !bearer {
			s.setSessionCookie(w, token, sess.Kind)
		}
	}
	return u, true
}

// requestToken is the bearer device key, else the session cookie.
func requestToken(r *http.Request) (token string, bearer bool) {
	if h := r.Header.Get("Authorization"); len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:]), true
	}
	if v := SessionCookie(r); v != "" {
		return v, false
	}
	return "", false
}

// SessionCookie is the session cookie's value, under its new name or the old.
func SessionCookie(r *http.Request) string {
	for _, n := range []string{CookieName, OldCookieName} {
		if c, err := r.Cookie(n); err == nil && c.Value != "" {
			return c.Value
		}
	}
	return ""
}

// startSession creates a session for u, replacing the one the request came
// with (if any), and sets the cookie.
func (s *Service) startSession(w http.ResponseWriter, r *http.Request, u User, via string) error {
	if v := SessionCookie(r); v != "" {
		if err := s.store.DeleteSession(r.Context(), hashToken(v)); err != nil {
			s.log.Error("auth: delete replaced session", "err", err)
		}
	}
	token := randomToken(32)
	now := s.now()
	err := s.store.CreateSession(r.Context(), Session{
		TokenHash:  hashToken(token),
		UserID:     u.ID,
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(s.cfg.SessionTTL),
		Kind:       KindBrowser,
		Via:        via,
		UserAgent:  userAgent(r),
	})
	if err != nil {
		return err
	}
	s.setCookie(w, token)
	return nil
}

// setSessionCookie re-sends the cookie with the lifetime of its kind.
func (s *Service) setSessionCookie(w http.ResponseWriter, token, kind string) {
	if kind == KindDevice {
		s.setCookieAge(w, token, deviceCookieAge)
		return
	}
	s.setCookie(w, token)
}

func (s *Service) setCookie(w http.ResponseWriter, token string) {
	s.setCookieAge(w, token, s.cfg.SessionTTL)
}

func (s *Service) setCookieAge(w http.ResponseWriter, token string, age time.Duration) {
	s.expireOldCookie(w)
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(age / time.Second),
		HttpOnly: true,
		Secure:   !s.cfg.InsecureCookies,
		SameSite: http.SameSiteLaxMode,
	})
}

// expireOldCookie removes the pre-rename cookie (harmless when absent).
func (s *Service) expireOldCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: OldCookieName, Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: !s.cfg.InsecureCookies, SameSite: http.SameSiteLaxMode})
}

func (s *Service) clearCookie(w http.ResponseWriter) {
	s.expireOldCookie(w)
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   !s.cfg.InsecureCookies,
		SameSite: http.SameSiteLaxMode,
	})
}

// JSON helpers

type userJSON struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	IsAdmin bool   `json:"is_admin"`
}

func userResponse(u User) map[string]any {
	return map[string]any{"user": userJSON{ID: u.ID, Name: u.Name, IsAdmin: u.IsAdmin}}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// readBody reads the (size-limited) body, answering 400/413 itself on failure.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request too large")
		} else {
			writeError(w, http.StatusBadRequest, "bad request")
		}
		return nil, false
	}
	return b, true
}

// readJSON decodes the body into v; an empty body leaves v untouched.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	b, ok := readBody(w, r)
	if !ok {
		return false
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return true
	}
	if err := json.Unmarshal(b, v); err != nil {
		writeError(w, http.StatusBadRequest, "bad request")
		return false
	}
	return true
}

func (s *Service) internalError(w http.ResponseWriter, what string, err error) {
	s.log.Error("auth: "+what, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// logCeremony records why a ceremony failed. go-webauthn errors carry
// detail (expected origin, flag mismatches) that must not reach the client.
func (s *Service) logCeremony(what string, err error) {
	var pe *protocol.Error
	if errors.As(err, &pe) {
		s.log.Warn("auth: "+what, "type", pe.Type, "details", pe.Details, "info", pe.DevInfo)
		return
	}
	s.log.Warn("auth: "+what, "err", err)
}

// Messages sent to clients. Deliberately few and unspecific.
const (
	msgRegisterDenied = "registration not permitted"
	msgRegisterFailed = "registration failed"
	msgLoginFailed    = "sign-in failed"
	msgBadCeremony    = "ceremony expired or unknown, start again"
)

// Registration

func (s *Service) handleRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if !s.allowBegin(w, r) {
		return
	}
	var req struct {
		Name       string `json:"name"`
		Invite     string `json:"invite"`
		SetupToken string `json:"setup_token"`
		// AccessCode: an unbound access code stands in for an invite; the
		// account gets the name the admin gave the code.
		AccessCode string `json:"access_code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.AccessCode != "" && req.SetupToken == "" && req.Invite == "" {
		s.registerBeginWithCode(w, r, req.AccessCode)
		return
	}
	name, ok := cleanName(req.Name)
	if !ok {
		writeError(w, http.StatusBadRequest, "name must be 1 to 64 characters")
		return
	}

	c := &ceremony{name: name, handle: randomBytes(32)}
	switch {
	case req.SetupToken != "":
		// Compare first, so the answer does not depend on whether users exist
		// unless the caller already knows the token.
		if !s.setupTokenOK(req.SetupToken) {
			s.log.Warn("auth: first-user registration refused: setup token missing from config or wrong")
			writeError(w, http.StatusForbidden, msgRegisterDenied)
			return
		}
		has, err := s.store.HasUsers(r.Context())
		if err != nil {
			s.internalError(w, "count users", err)
			return
		}
		if has {
			s.log.Warn("auth: setup token presented but a user already exists")
			writeError(w, http.StatusForbidden, msgRegisterDenied)
			return
		}
		c.kind = ceremonyRegisterFirst
	case req.Invite != "":
		hash := hashToken(req.Invite)
		inv, err := s.store.InviteByHash(r.Context(), hash)
		if err != nil && !errors.Is(err, ErrNotFound) {
			s.internalError(w, "invite lookup", err)
			return
		}
		if err != nil || inv.Used() || !inv.ExpiresAt.After(s.now()) {
			s.log.Warn("auth: registration refused: invite unknown, used or expired")
			writeError(w, http.StatusForbidden, msgRegisterDenied)
			return
		}
		c.kind, c.inviteHash = ceremonyRegisterInvite, hash
	default:
		writeError(w, http.StatusForbidden, msgRegisterDenied)
		return
	}

	s.beginRegistration(w, r, c, nil)
}

func (s *Service) registerBeginWithCode(w http.ResponseWriter, r *http.Request, code string) {
	now := s.now()
	ip := clientIP(r)
	if !s.codeLimiter.allow(now, "ip:"+ip, codeFailsPerIP) {
		writeError(w, http.StatusTooManyRequests, msgTooMany)
		return
	}
	hash := hashToken(code)
	ac, err := s.store.AccessCodeByHash(r.Context(), hash)
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.internalError(w, "access code lookup", err)
		return
	}
	if err != nil || ac.UserID != 0 || !ac.usable(now) {
		s.codeLimiter.fail(now, "ip:"+ip)
		s.log.Warn("auth: registration refused: access code unknown, bound, revoked or expired", "ip", ip)
		writeError(w, http.StatusForbidden, msgRegisterDenied)
		return
	}
	c := &ceremony{kind: ceremonyRegisterCode, name: ac.AccountName, handle: randomBytes(32), codeHash: hash}
	s.beginRegistration(w, r, c, nil)
}

// beginRegistration starts a passkey creation for c.handle / c.name and
// answers with {ceremony, publicKey}.
func (s *Service) beginRegistration(w http.ResponseWriter, r *http.Request, c *ceremony, existing []webauthn.Credential) {
	user := &waUser{handle: c.handle, name: c.name, creds: existing}
	opts := []webauthn.RegistrationOption{
		webauthn.WithExclusions(webauthn.Credentials(existing).CredentialDescriptors()),
	}
	if o := r.Header.Get("Origin"); o != "" {
		opts = append(opts, webauthn.WithRegistrationOrigin(o))
	}
	creation, session, err := s.wa.BeginRegistration(user, opts...)
	if err != nil {
		s.internalError(w, "begin registration", err)
		return
	}
	c.session = *session
	id := s.ceremonies.put(c, s.now())
	writeJSON(w, http.StatusOK, map[string]any{"ceremony": id, "publicKey": creation.Response})
}

// finishRegistration verifies the browser's attestation response against the
// ceremony and returns the credential row to store (UserID not set).
func (s *Service) finishRegistration(w http.ResponseWriter, r *http.Request, c *ceremony, existing []webauthn.Credential, passkeyName string) (Credential, bool) {
	body, ok := readBody(w, r)
	if !ok {
		return Credential{}, false
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(body)
	if err != nil {
		s.logCeremony("registration response unparseable", err)
		writeError(w, http.StatusBadRequest, msgRegisterFailed)
		return Credential{}, false
	}
	user := &waUser{handle: c.handle, name: c.name, creds: existing}
	cred, err := s.wa.CreateCredential(user, c.session, parsed)
	if err != nil {
		s.logCeremony("registration verification failed", err)
		writeError(w, http.StatusBadRequest, msgRegisterFailed)
		return Credential{}, false
	}
	data, err := json.Marshal(cred)
	if err != nil {
		s.internalError(w, "encode credential", err)
		return Credential{}, false
	}
	return Credential{
		CredentialID: cred.ID,
		Name:         passkeyName,
		Data:         data,
		CreatedAt:    s.now(),
	}, true
}

func (s *Service) handleRegisterFinish(w http.ResponseWriter, r *http.Request) {
	c := s.ceremonies.take(r.URL.Query().Get("ceremony"), s.now(), ceremonyRegisterFirst, ceremonyRegisterInvite, ceremonyRegisterCode)
	if c == nil {
		writeError(w, http.StatusBadRequest, msgBadCeremony)
		return
	}
	cred, ok := s.finishRegistration(w, r, c, nil, defaultPasskey)
	if !ok {
		return
	}

	now := s.now()
	u := User{Name: c.name, Handle: c.handle, CreatedAt: now}
	var err error
	switch c.kind {
	case ceremonyRegisterFirst:
		u.IsAdmin = true
		u, err = s.store.CreateFirstUser(r.Context(), u, cred)
	case ceremonyRegisterCode:
		u, err = s.store.CreateCodeUser(r.Context(), c.codeHash, now, userAgent(r), u, &cred)
	default:
		u, err = s.store.CreateInvitedUser(r.Context(), c.inviteHash, now, u, &cred)
	}
	switch {
	case errors.Is(err, ErrUsersExist), errors.Is(err, ErrInviteInvalid), errors.Is(err, ErrAccessCodeInvalid):
		s.log.Warn("auth: registration lost a race or invite no longer valid", "err", err)
		writeError(w, http.StatusForbidden, msgRegisterDenied)
		return
	case errors.Is(err, ErrCredentialExists):
		s.log.Warn("auth: registration with an already registered credential id")
		writeError(w, http.StatusBadRequest, msgRegisterFailed)
		return
	case err != nil:
		s.internalError(w, "create user", err)
		return
	}
	s.log.Info("auth: user registered", "user", u.ID, "admin", u.IsAdmin)

	if err := s.startSession(w, r, u, "passkey"); err != nil {
		s.internalError(w, "create session", err)
		return
	}
	writeJSON(w, http.StatusOK, userResponse(u))
}

// Login

// beginsPerIP is how many sign-in or registration ceremonies one address
// may start in the limiter's window (15 minutes).
const beginsPerIP = 60

// allowBegin counts a ceremony started from the caller's address.
func (s *Service) allowBegin(w http.ResponseWriter, r *http.Request) bool {
	ip, now := clientIP(r), s.now()
	if !s.beginLimiter.allow(now, "ip:"+ip, beginsPerIP) {
		s.log.Warn("auth: sign-in ceremonies rate limited", "ip", ip)
		writeError(w, http.StatusTooManyRequests, msgTooMany)
		return false
	}
	s.beginLimiter.fail(now, "ip:"+ip)
	return true
}

func (s *Service) handleLoginBegin(w http.ResponseWriter, r *http.Request) {
	if !s.allowBegin(w, r) {
		return
	}
	opts := []webauthn.LoginOption{webauthn.WithUserVerification(protocol.VerificationPreferred)}
	if o := r.Header.Get("Origin"); o != "" {
		opts = append(opts, webauthn.WithLoginOrigin(o))
	}
	assertion, session, err := s.wa.BeginDiscoverableLogin(opts...)
	if err != nil {
		s.internalError(w, "begin login", err)
		return
	}
	id := s.ceremonies.put(&ceremony{kind: ceremonyLogin, session: *session}, s.now())
	writeJSON(w, http.StatusOK, map[string]any{"ceremony": id, "publicKey": assertion.Response})
}

func (s *Service) handleLoginFinish(w http.ResponseWriter, r *http.Request) {
	c := s.ceremonies.take(r.URL.Query().Get("ceremony"), s.now(), ceremonyLogin)
	if c == nil {
		writeError(w, http.StatusBadRequest, msgBadCeremony)
		return
	}
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body)
	if err != nil {
		s.logCeremony("login response unparseable", err)
		writeError(w, http.StatusUnauthorized, msgLoginFailed)
		return
	}

	var (
		user   User
		stored []Credential
	)
	lookup := func(_, handle []byte) (webauthn.User, error) {
		var err error
		if user, err = s.store.UserByHandle(r.Context(), handle); err != nil {
			return nil, err
		}
		if stored, err = s.store.CredentialsByUser(r.Context(), user.ID); err != nil {
			return nil, err
		}
		return &waUser{handle: user.Handle, name: user.Name, creds: s.decodeCredentials(stored)}, nil
	}
	_, cred, err := s.wa.ValidatePasskeyLogin(lookup, c.session, parsed)
	if err != nil {
		s.logCeremony("login verification failed", err)
		writeError(w, http.StatusUnauthorized, msgLoginFailed)
		return
	}

	i := indexCredential(stored, cred.ID)
	if i < 0 { // cannot happen: the library matched it against this list
		s.internalError(w, "login", errors.New("validated credential not in stored list"))
		return
	}
	row := stored[i]

	// A sign counter that did not increase means the passkey may have been
	// cloned. Refuse the sign-in and leave the stored record (and its
	// counter) untouched, so the authenticator holding the higher counter
	// keeps working. Synced passkeys always report 0 and never trip this.
	if cred.Authenticator.CloneWarning {
		s.log.Warn("auth: sign counter did not increase, possible cloned passkey; sign-in refused",
			"user", user.ID, "passkey", row.ID)
		writeError(w, http.StatusUnauthorized, msgLoginFailed)
		return
	}

	data, err := json.Marshal(cred)
	if err != nil {
		s.internalError(w, "encode credential", err)
		return
	}
	// The new sign count must be stored before the session is issued,
	// otherwise a replayed counter would go unnoticed next time.
	if err := s.store.UpdateCredentialData(r.Context(), user.ID, row.ID, data, s.now()); err != nil {
		s.internalError(w, "update credential", err)
		return
	}
	if err := s.startSession(w, r, user, "passkey"); err != nil {
		s.internalError(w, "create session", err)
		return
	}
	writeJSON(w, http.StatusOK, userResponse(user))
}

// decodeCredentials turns stored rows into go-webauthn credentials. A row
// that does not decode is skipped (that passkey stops working) and logged.
func (s *Service) decodeCredentials(rows []Credential) []webauthn.Credential {
	out := make([]webauthn.Credential, 0, len(rows))
	for _, row := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal(row.Data, &c); err != nil {
			s.log.Error("auth: stored credential does not decode", "passkey", row.ID, "err", err)
			continue
		}
		out = append(out, c)
	}
	return out
}

func indexCredential(rows []Credential, credentialID []byte) int {
	for i, row := range rows {
		if bytes.Equal(row.CredentialID, credentialID) {
			return i
		}
	}
	return -1
}

func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	if tok, _ := requestToken(r); tok != "" {
		if err := s.store.DeleteSession(r.Context(), hashToken(tok)); err != nil {
			s.internalError(w, "delete session", err)
			return
		}
	}
	s.clearCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleMe(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	writeJSON(w, http.StatusOK, userResponse(u))
}

// Passkey management

type passkeyJSON struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	// BackedUp: the passkey is synced by its provider (iCloud Keychain,
	// Google Password Manager, ...) as of its last use.
	BackedUp bool `json:"backed_up"`
}

func passkeyResponse(row Credential) passkeyJSON {
	p := passkeyJSON{ID: row.ID, Name: row.Name, CreatedAt: row.CreatedAt.UTC()}
	if !row.LastUsedAt.IsZero() {
		t := row.LastUsedAt.UTC()
		p.LastUsedAt = &t
	}
	var c webauthn.Credential
	if json.Unmarshal(row.Data, &c) == nil {
		p.BackedUp = c.Flags.BackupState
	}
	return p
}

func (s *Service) handlePasskeyBegin(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	req := struct {
		Name string `json:"name"`
	}{Name: defaultPasskey}
	if !readJSON(w, r, &req) {
		return
	}
	// The ceremony's name is what the authenticator shows for the account,
	// so it stays the user's name; the passkey label travels separately.
	label, ok := cleanName(req.Name)
	if !ok {
		writeError(w, http.StatusBadRequest, "name must be 1 to 64 characters")
		return
	}
	rows, err := s.store.CredentialsByUser(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, "list credentials", err)
		return
	}
	c := &ceremony{kind: ceremonyAddPasskey, name: u.Name, handle: u.Handle, userID: u.ID, label: label}
	s.beginRegistration(w, r, c, s.decodeCredentials(rows))
}

func (s *Service) handlePasskeyFinish(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	c := s.ceremonies.take(r.URL.Query().Get("ceremony"), s.now(), ceremonyAddPasskey)
	if c == nil || c.userID != u.ID {
		writeError(w, http.StatusBadRequest, msgBadCeremony)
		return
	}
	rows, err := s.store.CredentialsByUser(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, "list credentials", err)
		return
	}
	cred, ok := s.finishRegistration(w, r, c, s.decodeCredentials(rows), c.label)
	if !ok {
		return
	}
	cred.UserID = u.ID
	cred, err = s.store.AddCredential(r.Context(), cred)
	switch {
	case errors.Is(err, ErrCredentialExists):
		s.log.Warn("auth: add passkey with an already registered credential id", "user", u.ID)
		writeError(w, http.StatusBadRequest, msgRegisterFailed)
		return
	case err != nil:
		s.internalError(w, "add credential", err)
		return
	}
	s.log.Info("auth: passkey added", "user", u.ID, "passkey", cred.ID)
	writeJSON(w, http.StatusOK, map[string]any{"passkey": passkeyResponse(cred)})
}

func (s *Service) handlePasskeyList(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	rows, err := s.store.CredentialsByUser(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, "list credentials", err)
		return
	}
	out := make([]passkeyJSON, 0, len(rows))
	for _, row := range rows {
		out = append(out, passkeyResponse(row))
	}
	writeJSON(w, http.StatusOK, map[string]any{"passkeys": out})
}

func passkeyID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "not found")
		return 0, false
	}
	return id, true
}

func (s *Service) handlePasskeyRename(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	id, ok := passkeyID(w, r)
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
	switch err := s.store.RenameCredential(r.Context(), u.ID, id, name); {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case err != nil:
		s.internalError(w, "rename credential", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Service) handlePasskeyDelete(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	id, ok := passkeyID(w, r)
	if !ok {
		return
	}
	switch err := s.store.DeleteCredential(r.Context(), u.ID, id); {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, ErrLastCredential):
		writeError(w, http.StatusConflict, "cannot delete your only passkey")
	case err != nil:
		s.internalError(w, "delete credential", err)
	default:
		s.log.Info("auth: passkey deleted", "user", u.ID, "passkey", id)
		w.WriteHeader(http.StatusNoContent)
	}
}

// Invites

type inviteJSON struct {
	ID        int64      `json:"id"`
	CreatedBy int64      `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedBy    *int64     `json:"used_by"`
	UsedAt    *time.Time `json:"used_at"`
}

func (s *Service) handleInviteCreate(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFrom(r.Context())
	code, inv, err := s.CreateInvite(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, "create invite", err)
		return
	}
	s.log.Info("auth: invite created", "by", u.ID, "invite", inv.ID)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         inv.ID,
		"code":       code,
		"expires_at": inv.ExpiresAt.UTC(),
	})
}

func (s *Service) handleInviteList(w http.ResponseWriter, r *http.Request) {
	invs, err := s.store.ListInvites(r.Context())
	if err != nil {
		s.internalError(w, "list invites", err)
		return
	}
	out := make([]inviteJSON, 0, len(invs))
	for _, inv := range invs {
		j := inviteJSON{ID: inv.ID, CreatedBy: inv.CreatedBy, CreatedAt: inv.CreatedAt.UTC(), ExpiresAt: inv.ExpiresAt.UTC()}
		if inv.Used() { // used_by is cleared when that account is deleted; used_at stays
			by, at := inv.UsedBy, inv.UsedAt.UTC()
			j.UsedBy, j.UsedAt = &by, &at
		}
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": out})
}

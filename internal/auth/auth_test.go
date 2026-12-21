// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/descope/virtualwebauthn"
)

const (
	testRPID   = "phon.test"
	testOrigin = "https://phon.test"
	testSetup  = "operator-setup-token"
)

// env is a Service on a fake clock behind a real ServeMux.
type env struct {
	t     *testing.T
	svc   *Service
	store *MemStore
	mux   *http.ServeMux
	now   time.Time
	logs  *strings.Builder
}

func newEnv(t *testing.T, mod func(*Config)) *env {
	t.Helper()
	e := &env{t: t, store: NewMemStore(), mux: http.NewServeMux(), logs: &strings.Builder{},
		now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	cfg := Config{
		RPID:       testRPID,
		Origins:    []string{testOrigin},
		SetupToken: testSetup,
		Logger:     slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:        func() time.Time { return e.now },
	}
	if mod != nil {
		mod(&cfg)
	}
	svc, err := New(cfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	e.svc = svc
	svc.Routes(e.mux)
	return e
}

func (e *env) advance(d time.Duration) { e.now = e.now.Add(d) }

// browser is one user agent: a cookie jar of one, an origin, and passkeys.
type browser struct {
	e           *env
	cookie      string
	lastCookie  *http.Cookie
	origin      string // Origin header; "" sends none
	contentType string
	bearer      string // device key sent as Authorization: Bearer
	remote      string // RemoteAddr; "" = httptest's default
}

func (e *env) browser() *browser {
	return &browser{e: e, origin: testOrigin, contentType: "application/json"}
}

func (b *browser) do(method, path, body string) *httptest.ResponseRecorder {
	b.e.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if method != http.MethodGet {
		if b.origin != "" {
			r.Header.Set("Origin", b.origin)
		}
		if b.contentType != "" {
			r.Header.Set("Content-Type", b.contentType)
		}
	}
	if b.cookie != "" {
		r.AddCookie(&http.Cookie{Name: CookieName, Value: b.cookie})
	}
	if b.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+b.bearer)
	}
	if b.remote != "" {
		r.RemoteAddr = b.remote
	}
	w := httptest.NewRecorder()
	b.e.mux.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name != CookieName {
			continue
		}
		b.lastCookie = c
		if c.MaxAge < 0 {
			b.cookie = ""
		} else {
			b.cookie = c.Value
		}
	}
	return w
}

func (b *browser) want(status int, method, path, body string) map[string]any {
	b.e.t.Helper()
	w := b.do(method, path, body)
	if w.Code != status {
		b.e.t.Fatalf("%s %s: status %d, want %d; body %s", method, path, w.Code, status, w.Body)
	}
	var out map[string]any
	if raw, _ := io.ReadAll(w.Body); len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			b.e.t.Fatalf("%s %s: body is not JSON: %s", method, path, raw)
		}
	}
	return out
}

// device is a virtual authenticator holding one passkey.
type device struct {
	rp   virtualwebauthn.RelyingParty
	auth virtualwebauthn.Authenticator
	cred virtualwebauthn.Credential
}

// begin posts to a begin endpoint and returns the ceremony id and the raw
// response (which virtualwebauthn parses: it has a "publicKey" member).
func (b *browser) begin(path, body string) (ceremony, options string) {
	b.e.t.Helper()
	w := b.do("POST", path, body)
	if w.Code != http.StatusOK {
		b.e.t.Fatalf("POST %s: status %d; body %s", path, w.Code, w.Body)
	}
	options = w.Body.String()
	var v struct {
		Ceremony  string          `json:"ceremony"`
		PublicKey json.RawMessage `json:"publicKey"`
	}
	if err := json.Unmarshal([]byte(options), &v); err != nil || v.Ceremony == "" || len(v.PublicKey) == 0 {
		b.e.t.Fatalf("POST %s: bad begin response %s", path, options)
	}
	return v.Ceremony, options
}

// attest creates a new passkey on a new device for the given creation options.
func (b *browser) attest(options string) (*device, string) {
	b.e.t.Helper()
	opts, err := virtualwebauthn.ParseAttestationOptions(options)
	if err != nil {
		b.e.t.Fatal(err)
	}
	d := &device{
		rp:   virtualwebauthn.RelyingParty{ID: testRPID, Name: "Phon", Origin: testOrigin},
		auth: virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{UserHandle: []byte(opts.UserID)}),
		cred: virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2),
	}
	resp := virtualwebauthn.CreateAttestationResponse(d.rp, d.auth, d.cred, *opts)
	d.auth.AddCredential(d.cred)
	return d, resp
}

// register runs a whole registration; body is the register/begin request.
func (b *browser) register(body string) *device {
	b.e.t.Helper()
	ceremony, options := b.begin("/api/auth/register/begin", body)
	d, resp := b.attest(options)
	b.want(200, "POST", "/api/auth/register/finish?ceremony="+ceremony, resp)
	return d
}

func (b *browser) addPasskey(name string) *device {
	b.e.t.Helper()
	ceremony, options := b.begin("/api/auth/passkeys/begin", `{"name":"`+name+`"}`)
	d, resp := b.attest(options)
	b.want(200, "POST", "/api/auth/passkeys/finish?ceremony="+ceremony, resp)
	return d
}

func (b *browser) assert(d *device, options string) string {
	b.e.t.Helper()
	opts, err := virtualwebauthn.ParseAssertionOptions(options)
	if err != nil {
		b.e.t.Fatal(err)
	}
	return virtualwebauthn.CreateAssertionResponse(d.rp, d.auth, d.cred, *opts)
}

// login runs a whole sign-in and returns the finish response.
func (b *browser) login(d *device) *httptest.ResponseRecorder {
	b.e.t.Helper()
	ceremony, options := b.begin("/api/auth/login/begin", "")
	return b.do("POST", "/api/auth/login/finish?ceremony="+ceremony, b.assert(d, options))
}

func (b *browser) invite() string {
	b.e.t.Helper()
	out := b.want(201, "POST", "/api/auth/invites", "")
	code, _ := out["code"].(string)
	if len(code) < 32 || out["expires_at"] == nil {
		b.e.t.Fatalf("bad invite response %v", out)
	}
	return code
}

func userOf(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	u, ok := out["user"].(map[string]any)
	if !ok {
		t.Fatalf("no user in %v", out)
	}
	return u
}

// bootstrap registers the admin and returns their browser and passkey.
func (e *env) bootstrap() (*browser, *device) {
	e.t.Helper()
	b := e.browser()
	d := b.register(`{"name":"Admin","setup_token":"` + testSetup + `"}`)
	return b, d
}

func TestFirstUserBootstrap(t *testing.T) {
	t.Run("refused when no setup token is configured", func(t *testing.T) {
		e := newEnv(t, func(c *Config) { c.SetupToken = "" })
		b := e.browser()
		b.want(403, "POST", "/api/auth/register/begin", `{"name":"A","setup_token":""}`)
		b.want(403, "POST", "/api/auth/register/begin", `{"name":"A","setup_token":"anything"}`)
		b.want(403, "POST", "/api/auth/register/begin", `{"name":"A"}`)
	})

	t.Run("wrong or missing token", func(t *testing.T) {
		e := newEnv(t, nil)
		b := e.browser()
		b.want(403, "POST", "/api/auth/register/begin", `{"name":"A","setup_token":"wrong"}`)
		b.want(403, "POST", "/api/auth/register/begin", `{"name":"A"}`)
		b.want(403, "POST", "/api/auth/register/begin", `{"name":"A","invite":"nope"}`)
		b.want(400, "POST", "/api/auth/register/begin", `{"name":"  ","setup_token":"`+testSetup+`"}`)
		if has, _ := e.store.HasUsers(context.Background()); has {
			t.Fatal("a user was created")
		}
	})

	t.Run("right token makes an admin and signs in", func(t *testing.T) {
		e := newEnv(t, nil)
		b := e.browser()
		ceremony, options := b.begin("/api/auth/register/begin", `{"name":" Ada ","setup_token":"`+testSetup+`"}`)

		var opts struct {
			PublicKey struct {
				RP   struct{ ID string }
				User struct{ Name string }
				Sel  struct {
					ResidentKey      string
					UserVerification string
				} `json:"authenticatorSelection"`
			}
		}
		json.Unmarshal([]byte(options), &opts)
		pk := opts.PublicKey
		if pk.RP.ID != testRPID || pk.User.Name != "Ada" || pk.Sel.ResidentKey != "required" || pk.Sel.UserVerification != "preferred" {
			t.Fatalf("creation options: %+v", pk)
		}

		_, resp := b.attest(options)
		u := userOf(t, b.want(200, "POST", "/api/auth/register/finish?ceremony="+ceremony, resp))
		if u["name"] != "Ada" || u["is_admin"] != true || u["id"] != float64(1) {
			t.Fatalf("user: %v", u)
		}
		c := b.lastCookie
		if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge != 90*24*3600 || len(c.Value) != 43 {
			t.Fatalf("cookie: %+v", c)
		}
		if got := userOf(t, b.want(200, "GET", "/api/auth/me", "")); got["name"] != "Ada" {
			t.Fatalf("me: %v", got)
		}

		// The setup token is dead once a user exists.
		e.browser().want(403, "POST", "/api/auth/register/begin", `{"name":"B","setup_token":"`+testSetup+`"}`)
	})

	t.Run("two concurrent bootstraps: only one wins", func(t *testing.T) {
		e := newEnv(t, nil)
		b1, b2 := e.browser(), e.browser()
		body := `{"name":"A","setup_token":"` + testSetup + `"}`
		c1, o1 := b1.begin("/api/auth/register/begin", body)
		c2, o2 := b2.begin("/api/auth/register/begin", body)
		_, r1 := b1.attest(o1)
		_, r2 := b2.attest(o2)
		b1.want(200, "POST", "/api/auth/register/finish?ceremony="+c1, r1)
		b2.want(403, "POST", "/api/auth/register/finish?ceremony="+c2, r2)
		if b2.cookie != "" {
			t.Fatal("loser got a session")
		}
	})

	t.Run("insecure cookies for localhost development", func(t *testing.T) {
		e := newEnv(t, func(c *Config) { c.InsecureCookies = true })
		b, _ := e.bootstrap()
		if b.lastCookie.Secure {
			t.Fatal("cookie is Secure")
		}
	})
}

func TestInvites(t *testing.T) {
	e := newEnv(t, nil)
	admin, _ := e.bootstrap()

	code := admin.invite()
	guest := e.browser()
	guest.register(`{"name":"Guest","invite":"` + code + `"}`)
	u := userOf(t, guest.want(200, "GET", "/api/auth/me", ""))
	if u["is_admin"] != false || u["name"] != "Guest" {
		t.Fatalf("guest: %v", u)
	}

	t.Run("reused", func(t *testing.T) {
		e.browser().want(403, "POST", "/api/auth/register/begin", `{"name":"Again","invite":"`+code+`"}`)
	})

	t.Run("one invite, two ceremonies: only one user", func(t *testing.T) {
		code := admin.invite()
		body := `{"name":"Twin","invite":"` + code + `"}`
		b1, b2 := e.browser(), e.browser()
		c1, o1 := b1.begin("/api/auth/register/begin", body)
		c2, o2 := b2.begin("/api/auth/register/begin", body)
		_, r1 := b1.attest(o1)
		_, r2 := b2.attest(o2)
		b1.want(200, "POST", "/api/auth/register/finish?ceremony="+c1, r1)
		b2.want(403, "POST", "/api/auth/register/finish?ceremony="+c2, r2)
	})

	t.Run("same name is fine and leaks nothing", func(t *testing.T) {
		e.browser().register(`{"name":"Guest","invite":"` + admin.invite() + `"}`)
	})

	t.Run("expired", func(t *testing.T) {
		code := admin.invite()
		e.advance(7*24*time.Hour + time.Second)
		defer e.advance(-7*24*time.Hour - time.Second)
		e.browser().want(403, "POST", "/api/auth/register/begin", `{"name":"Late","invite":"`+code+`"}`)
	})

	t.Run("admin only", func(t *testing.T) {
		guest.want(403, "POST", "/api/auth/invites", "")
		guest.want(403, "GET", "/api/auth/invites", "")
		e.browser().want(401, "POST", "/api/auth/invites", "")
		e.browser().want(401, "GET", "/api/auth/invites", "")

		list := admin.want(200, "GET", "/api/auth/invites", "")["invites"].([]any)
		if len(list) != 4 {
			t.Fatalf("%d invites, want 4", len(list))
		}
		var used int
		for _, v := range list {
			inv := v.(map[string]any)
			if _, has := inv["code"]; has {
				t.Fatal("invite list exposes codes")
			}
			if inv["used_by"] != nil {
				used++
			}
		}
		if used != 3 {
			t.Fatalf("%d used invites, want 3", used)
		}
	})

	t.Run("codes are stored hashed and never logged", func(t *testing.T) {
		code := admin.invite()
		if _, err := e.store.InviteByHash(context.Background(), code); err == nil {
			t.Fatal("invite stored under its plain code")
		}
		e.browser().want(403, "POST", "/api/auth/register/begin", `{"name":"X","invite":"`+code+`x"}`)
		for _, secret := range []string{code, testSetup, admin.cookie} {
			if strings.Contains(e.logs.String(), secret) {
				t.Fatal("a secret was logged")
			}
		}
	})
}

func TestLogin(t *testing.T) {
	e := newEnv(t, nil)
	admin, dev := e.bootstrap()
	admin.want(204, "POST", "/api/auth/logout", "")
	admin.want(401, "GET", "/api/auth/me", "")

	t.Run("usernameless sign-in", func(t *testing.T) {
		b := e.browser()
		_, options := b.begin("/api/auth/login/begin", "")
		var opts struct {
			PublicKey struct {
				RPID             string
				UserVerification string
				AllowCredentials []any
			}
		}
		json.Unmarshal([]byte(options), &opts)
		if opts.PublicKey.RPID != testRPID || opts.PublicKey.UserVerification != "preferred" || len(opts.PublicKey.AllowCredentials) != 0 {
			t.Fatalf("assertion options: %+v", opts.PublicKey)
		}

		e.advance(time.Hour)
		w := b.login(dev)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"Admin"`) {
			t.Fatalf("login: %d %s", w.Code, w.Body)
		}
		b.want(200, "GET", "/api/auth/me", "")

		creds, _ := e.store.CredentialsByUser(context.Background(), 1)
		if len(creds) != 1 || !creds[0].LastUsedAt.Equal(e.now) {
			t.Fatalf("credential not updated after login: %+v", creds)
		}
	})

	t.Run("signing in again replaces the session", func(t *testing.T) {
		b := e.browser()
		b.login(dev)
		old := b.cookie
		if w := b.login(dev); w.Code != 200 || b.cookie == old {
			t.Fatalf("second login: %d", w.Code)
		}
		stale := e.browser()
		stale.cookie = old
		stale.want(401, "GET", "/api/auth/me", "")
	})

	t.Run("response collected at another origin", func(t *testing.T) {
		b := e.browser()
		evil := *dev
		evil.rp.Origin = "https://evil.example"
		if w := b.login(&evil); w.Code != 401 || b.cookie != "" {
			t.Fatalf("login from wrong origin: %d", w.Code)
		}
	})

	t.Run("wrong relying party", func(t *testing.T) {
		b := e.browser()
		evil := *dev
		evil.rp.ID = "evil.example"
		if w := b.login(&evil); w.Code != 401 {
			t.Fatalf("login for wrong rp: %d", w.Code)
		}
	})

	t.Run("unknown passkey", func(t *testing.T) {
		b := e.browser()
		stranger := *dev
		stranger.cred = virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
		if w := b.login(&stranger); w.Code != 401 {
			t.Fatalf("login with unknown passkey: %d", w.Code)
		}
		forged := *dev // right credential id, someone else's key
		forged.cred = virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
		forged.cred.ID = dev.cred.ID
		if w := b.login(&forged); w.Code != 401 {
			t.Fatalf("login with forged signature: %d", w.Code)
		}
	})

	t.Run("sign counter going backwards is refused", func(t *testing.T) {
		b := e.browser()
		d := *dev
		d.cred.Counter = 5
		if w := b.login(&d); w.Code != 200 {
			t.Fatalf("login with counter 5: %d %s", w.Code, w.Body)
		}
		d.cred.Counter = 3
		if w := e.browser().login(&d); w.Code != 401 {
			t.Fatalf("login with counter 3 after 5: %d", w.Code)
		}
		if !strings.Contains(e.logs.String(), "possible cloned passkey") {
			t.Fatal("clone warning not logged")
		}
		d.cred.Counter = 6 // the genuine authenticator still works
		if w := e.browser().login(&d); w.Code != 200 {
			t.Fatalf("login with counter 6: %d", w.Code)
		}
	})
}

func TestCrossSiteRejected(t *testing.T) {
	e := newEnv(t, nil)
	admin, _ := e.bootstrap()

	evil := e.browser()
	evil.cookie = admin.cookie
	evil.origin = "https://evil.example"
	for _, path := range []string{"register/begin", "login/begin", "logout", "invites", "passkeys/begin"} {
		evil.want(403, "POST", "/api/auth/"+path, `{}`)
	}
	evil.want(403, "DELETE", "/api/auth/passkeys/1", "")
	evil.want(403, "PATCH", "/api/auth/passkeys/1", `{"name":"x"}`)
	admin.want(200, "GET", "/api/auth/me", "") // the logout above did nothing

	form := e.browser()
	form.cookie = admin.cookie
	form.origin = "" // e.g. an old browser posting a cross-site form
	form.contentType = "text/plain"
	form.want(415, "POST", "/api/auth/logout", "")
	form.want(415, "POST", "/api/auth/invites", "")
	form.contentType = ""
	form.want(415, "POST", "/api/auth/login/begin", "")
	form.contentType = "application/json; charset=utf-8"
	form.want(200, "POST", "/api/auth/login/begin", "")

	big := e.browser()
	big.want(413, "POST", "/api/auth/register/begin", `{"name":"`+strings.Repeat("a", maxBodyBytes)+`"}`)
}

func TestPasskeys(t *testing.T) {
	e := newEnv(t, nil)
	admin, first := e.bootstrap()
	guest := e.browser()
	guest.register(`{"name":"Guest","invite":"` + admin.invite() + `"}`)

	e.browser().want(401, "GET", "/api/auth/passkeys", "")
	e.browser().want(401, "POST", "/api/auth/passkeys/begin", "")

	list := func(b *browser) []map[string]any {
		t.Helper()
		var out []map[string]any
		for _, v := range b.want(200, "GET", "/api/auth/passkeys", "")["passkeys"].([]any) {
			out = append(out, v.(map[string]any))
		}
		return out
	}

	if l := list(admin); len(l) != 1 || l[0]["name"] != "Passkey" || l[0]["last_used_at"] != nil {
		t.Fatalf("initial passkeys: %v", l)
	}
	admin.want(409, "DELETE", "/api/auth/passkeys/1", "")

	second := admin.addPasskey("Laptop")
	l := list(admin)
	if len(l) != 2 || l[1]["name"] != "Laptop" {
		t.Fatalf("after adding: %v", l)
	}
	laptopID := int64(l[1]["id"].(float64))

	// The creation options exclude the passkeys the user already has.
	_, options := admin.begin("/api/auth/passkeys/begin", "")
	var opts struct {
		PublicKey struct {
			ExcludeCredentials []any
			User               struct{ Name string }
		}
	}
	json.Unmarshal([]byte(options), &opts)
	if len(opts.PublicKey.ExcludeCredentials) != 2 || opts.PublicKey.User.Name != "Admin" {
		t.Fatalf("add-passkey options: %+v", opts.PublicKey)
	}

	t.Run("both passkeys sign in to the same account", func(t *testing.T) {
		for _, d := range []*device{first, second} {
			b := e.browser()
			if w := b.login(d); w.Code != 200 || !strings.Contains(w.Body.String(), `"id":1`) {
				t.Fatalf("login: %d %s", w.Code, w.Body)
			}
		}
	})

	t.Run("a ceremony belongs to the user who began it", func(t *testing.T) {
		ceremony, options := admin.begin("/api/auth/passkeys/begin", "")
		_, resp := admin.attest(options)
		guest.want(400, "POST", "/api/auth/passkeys/finish?ceremony="+ceremony, resp)
		if len(list(guest)) != 1 {
			t.Fatal("guest gained a passkey")
		}
	})

	t.Run("rename", func(t *testing.T) {
		admin.want(204, "PATCH", "/api/auth/passkeys/1", `{"name":" iPhone "}`)
		admin.want(400, "PATCH", "/api/auth/passkeys/1", `{"name":""}`)
		admin.want(404, "PATCH", "/api/auth/passkeys/999", `{"name":"x"}`)
		admin.want(404, "PATCH", "/api/auth/passkeys/abc", `{"name":"x"}`)
		if l := list(admin); l[0]["name"] != "iPhone" {
			t.Fatalf("after rename: %v", l)
		}
	})

	t.Run("another user's passkey is out of reach", func(t *testing.T) {
		guestID := int64(list(guest)[0]["id"].(float64))
		path := "/api/auth/passkeys/" + jsonInt(guestID)
		admin.want(404, "DELETE", path, "")
		admin.want(404, "PATCH", path, `{"name":"mine now"}`)
		if l := list(guest); len(l) != 1 || l[0]["name"] != "Passkey" {
			t.Fatalf("guest passkeys: %v", l)
		}
	})

	t.Run("delete, but never the last", func(t *testing.T) {
		admin.want(204, "DELETE", "/api/auth/passkeys/1", "")
		admin.want(404, "DELETE", "/api/auth/passkeys/1", "")
		admin.want(409, "DELETE", "/api/auth/passkeys/"+jsonInt(laptopID), "")
		if l := list(admin); len(l) != 1 || l[0]["name"] != "Laptop" {
			t.Fatalf("after delete: %v", l)
		}
		if w := e.browser().login(first); w.Code != 401 {
			t.Fatalf("login with a deleted passkey: %d", w.Code)
		}
		if w := e.browser().login(second); w.Code != 200 {
			t.Fatalf("login with the remaining passkey: %d", w.Code)
		}
	})
}

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestSessions(t *testing.T) {
	const day = 24 * time.Hour

	t.Run("expires after 90 idle days", func(t *testing.T) {
		e := newEnv(t, nil)
		b, _ := e.bootstrap()
		e.advance(90*day - time.Second)
		// Not touched in between: this request is on the 90th day and extends it.
		b.want(200, "GET", "/api/auth/me", "")
		e.advance(90 * day)
		b.want(401, "GET", "/api/auth/me", "")
		if b.cookie != "" {
			t.Fatal("expired cookie not cleared")
		}
		if n, _ := e.store.DeleteExpiredSessions(context.Background(), e.now); n != 0 {
			t.Fatal("expired session left in the store")
		}
	})

	t.Run("sliding, refreshed at most once a day", func(t *testing.T) {
		e := newEnv(t, nil)
		b, _ := e.bootstrap()
		hash := hashToken(b.cookie)
		expiry := func() time.Time {
			s, _, err := e.store.SessionUser(context.Background(), hash)
			if err != nil {
				t.Fatal(err)
			}
			return s.ExpiresAt
		}
		first := expiry()

		e.advance(23 * time.Hour)
		b.lastCookie = nil
		b.want(200, "GET", "/api/auth/me", "")
		if !expiry().Equal(first) || b.lastCookie != nil {
			t.Fatal("session refreshed within a day")
		}

		e.advance(2 * time.Hour)
		b.want(200, "GET", "/api/auth/me", "")
		if want := e.now.Add(90 * day); !expiry().Equal(want) {
			t.Fatalf("expiry %v, want %v", expiry(), want)
		}
		if b.lastCookie == nil || b.lastCookie.MaxAge != 90*24*3600 || !b.lastCookie.Secure || !b.lastCookie.HttpOnly {
			t.Fatalf("cookie not re-sent on refresh: %+v", b.lastCookie)
		}
	})

	t.Run("logout revokes", func(t *testing.T) {
		e := newEnv(t, nil)
		b, _ := e.bootstrap()
		token := b.cookie
		b.want(204, "POST", "/api/auth/logout", "")
		if b.cookie != "" {
			t.Fatal("cookie not cleared")
		}
		thief := e.browser()
		thief.cookie = token
		thief.want(401, "GET", "/api/auth/me", "")
		b.want(204, "POST", "/api/auth/logout", "") // idempotent
	})

	t.Run("tokens are stored hashed", func(t *testing.T) {
		e := newEnv(t, nil)
		b, _ := e.bootstrap()
		if _, _, err := e.store.SessionUser(context.Background(), b.cookie); err == nil {
			t.Fatal("session stored under its plain token")
		}
		forged := e.browser()
		forged.cookie = hashToken(b.cookie)
		forged.want(401, "GET", "/api/auth/me", "")
	})

	t.Run("PurgeExpired", func(t *testing.T) {
		e := newEnv(t, nil)
		b, _ := e.bootstrap()
		b.begin("/api/auth/login/begin", "")
		e.advance(91 * day)
		if err := e.svc.PurgeExpired(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(e.store.sessions) != 0 || e.svc.ceremonies.len() != 0 {
			t.Fatal("expired state not purged")
		}
	})
}

func TestCeremonies(t *testing.T) {
	e := newEnv(t, nil)
	admin, dev := e.bootstrap()

	t.Run("login ceremony cannot be reused", func(t *testing.T) {
		b := e.browser()
		ceremony, options := b.begin("/api/auth/login/begin", "")
		resp := b.assert(dev, options)
		b.want(200, "POST", "/api/auth/login/finish?ceremony="+ceremony, resp)
		e.browser().want(400, "POST", "/api/auth/login/finish?ceremony="+ceremony, resp)
	})

	t.Run("a failed finish also burns the ceremony", func(t *testing.T) {
		b := e.browser()
		ceremony, options := b.begin("/api/auth/login/begin", "")
		b.want(401, "POST", "/api/auth/login/finish?ceremony="+ceremony, `{"id":"x"}`)
		b.want(400, "POST", "/api/auth/login/finish?ceremony="+ceremony, b.assert(dev, options))
	})

	t.Run("login ceremony expires after five minutes", func(t *testing.T) {
		b := e.browser()
		ceremony, options := b.begin("/api/auth/login/begin", "")
		e.advance(5 * time.Minute)
		b.want(400, "POST", "/api/auth/login/finish?ceremony="+ceremony, b.assert(dev, options))

		ceremony, options = b.begin("/api/auth/login/begin", "")
		e.advance(5*time.Minute - time.Second)
		b.want(200, "POST", "/api/auth/login/finish?ceremony="+ceremony, b.assert(dev, options))
	})

	t.Run("registration ceremony cannot be reused or outlive its TTL", func(t *testing.T) {
		b := e.browser()
		body := `{"name":"G","invite":"` + admin.invite() + `"}`
		ceremony, options := b.begin("/api/auth/register/begin", body)
		_, resp := b.attest(options)
		e.advance(6 * time.Minute)
		b.want(400, "POST", "/api/auth/register/finish?ceremony="+ceremony, resp)

		// The invite was not consumed by the failed attempt.
		ceremony, options = b.begin("/api/auth/register/begin", body)
		_, resp = b.attest(options)
		b.want(200, "POST", "/api/auth/register/finish?ceremony="+ceremony, resp)
		e.browser().want(400, "POST", "/api/auth/register/finish?ceremony="+ceremony, resp)
	})

	t.Run("missing, unknown or mismatched ceremony", func(t *testing.T) {
		b := e.browser()
		_, options := b.begin("/api/auth/login/begin", "")
		resp := b.assert(dev, options)
		b.want(400, "POST", "/api/auth/login/finish", resp)
		b.want(400, "POST", "/api/auth/login/finish?ceremony=nope", resp)

		// A login ceremony id is no good for finishing a registration, and
		// a response to one challenge does not satisfy another.
		login, _ := b.begin("/api/auth/login/begin", "")
		b.want(400, "POST", "/api/auth/register/finish?ceremony="+login, resp)
		other, _ := b.begin("/api/auth/login/begin", "")
		b.want(401, "POST", "/api/auth/login/finish?ceremony="+other, resp)
	})

	t.Run("state is bounded", func(t *testing.T) {
		b := e.browser()
		first, options := b.begin("/api/auth/login/begin", "")
		e.advance(time.Second) // the flood below is newer, so this one is evicted first
		for range maxCeremonies + 10 {
			e.svc.ceremonies.put(&ceremony{kind: ceremonyLogin}, e.now)
		}
		if n := e.svc.ceremonies.len(); n != maxCeremonies {
			t.Fatalf("%d ceremonies held, want %d", n, maxCeremonies)
		}
		b.want(400, "POST", "/api/auth/login/finish?ceremony="+first, b.assert(dev, options)) // displaced

		e.advance(ceremonyTTL)
		b.begin("/api/auth/login/begin", "")
		if n := e.svc.ceremonies.len(); n != 1 {
			t.Fatalf("%d ceremonies after expiry, want 1", n)
		}
	})
}

func TestRequireMiddleware(t *testing.T) {
	e := newEnv(t, nil)
	admin, _ := e.bootstrap()
	guest := e.browser()
	guest.register(`{"name":"Guest","invite":"` + admin.invite() + `"}`)

	whoami := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFrom(r.Context())
		if !ok || len(u.Handle) != 32 {
			t.Errorf("no user in context")
		}
		io.WriteString(w, u.Name)
	})
	e.mux.Handle("GET /app", e.svc.Require(whoami))
	e.mux.Handle("GET /admin", e.svc.RequireAdmin(whoami))

	if w := admin.do("GET", "/app", ""); w.Code != 200 || w.Body.String() != "Admin" {
		t.Fatalf("admin /app: %d %s", w.Code, w.Body)
	}
	if w := admin.do("GET", "/admin", ""); w.Code != 200 {
		t.Fatalf("admin /admin: %d", w.Code)
	}
	if w := guest.do("GET", "/app", ""); w.Code != 200 || w.Body.String() != "Guest" {
		t.Fatalf("guest /app: %d %s", w.Code, w.Body)
	}
	guest.want(403, "GET", "/admin", "")
	anon := e.browser()
	if out := anon.want(401, "GET", "/app", ""); out["error"] == nil {
		t.Fatalf("401 body: %v", out)
	}
	anon.want(401, "GET", "/admin", "")
	anon.cookie = "garbage"
	anon.want(401, "GET", "/app", "")

	if _, ok := UserFrom(context.Background()); ok {
		t.Fatal("UserFrom on an empty context")
	}
}

func TestConfigValidation(t *testing.T) {
	store := NewMemStore()
	bad := []Config{
		{},
		{RPID: "x.test"},
		{RPID: "x.test", Origins: []string{"x.test"}},
		{RPID: "x.test", Origins: []string{"https://x.test/"}},
		{RPID: "x.test", Origins: []string{"https://x.test/app"}},
		{RPID: "x.test", Origins: []string{"ftp://x.test"}},
	}
	for _, cfg := range bad {
		if _, err := New(cfg, store); err == nil {
			t.Errorf("New(%+v) succeeded", cfg)
		}
	}
	if _, err := New(Config{RPID: "localhost", Origins: []string{"http://localhost:8080"}}, store); err != nil {
		t.Errorf("development config rejected: %v", err)
	}
	if _, err := New(Config{RPID: "x.test", Origins: []string{"https://x.test"}}, nil); err == nil {
		t.Error("nil store accepted")
	}
}

// The native app's passkey requests carry no Origin header (its clientDataJSON
// origin is still https://<RP ID>). Registration and sign-in must keep working
// that way; see docs/api.md and native app requests 1-2.
func TestNativeClientWithoutOrigin(t *testing.T) {
	e := newEnv(t, nil)
	b := e.browser()
	b.origin = ""
	d := b.register(`{"name":"Native","setup_token":"` + testSetup + `"}`)
	b.want(204, "POST", "/api/auth/logout", "")
	n := e.browser()
	n.origin = ""
	if r := n.login(d); r.Code != 200 {
		t.Fatalf("native sign-in without Origin: %d %s", r.Code, r.Body.String())
	}
	n.want(200, "GET", "/api/auth/me", "")
}

// A browser signed in before the Phon rename holds wilco_session: it stays
// signed in, and signing out clears both names.
func TestOldCookieName(t *testing.T) {
	e := newEnv(t, nil)
	b, _ := e.bootstrap()
	token := b.cookie
	r := httptest.NewRequest("GET", "/api/auth/me", nil)
	r.AddCookie(&http.Cookie{Name: OldCookieName, Value: token})
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("old cookie: %d %s", w.Code, w.Body)
	}
	r = httptest.NewRequest("POST", "/api/auth/logout", strings.NewReader("{}"))
	r.Header.Set("Origin", testOrigin)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: OldCookieName, Value: token})
	w = httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	cleared := map[string]bool{}
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			cleared[c.Name] = true
		}
	}
	if !cleared[CookieName] || !cleared[OldCookieName] {
		t.Fatalf("logout %d cleared %v", w.Code, cleared)
	}
}

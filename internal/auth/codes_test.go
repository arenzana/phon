// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// accessCode creates a code as admin and returns it and its id.
func (b *browser) accessCode(body string) (string, float64) {
	b.e.t.Helper()
	out := b.want(201, "POST", "/api/auth/access-codes", body)
	code, _ := out["code"].(string)
	ac, _ := out["access_code"].(map[string]any)
	if len(code) < 32 || ac == nil {
		b.e.t.Fatalf("bad access code response %v", out)
	}
	id, _ := ac["id"].(float64)
	return code, id
}

func codeBody(name, code string) string {
	return fmt.Sprintf(`{"username":%q,"code":%q}`, name, code)
}

func TestAccessCodes(t *testing.T) {
	e := newEnv(t, nil)
	admin, _ := e.bootstrap()
	guest := e.browser()
	guest.register(`{"name":"Review","invite":"` + admin.invite() + `"}`)
	guest.want(204, "POST", "/api/auth/logout", "")

	t.Run("sign in to an existing account", func(t *testing.T) {
		code, _ := admin.accessCode(`{"user_id":2,"label":"App Review"}`)
		b := e.browser()
		b.origin = "" // the native app sends no Origin
		u := userOf(t, b.want(200, "POST", "/api/auth/code", codeBody(" review ", code)))
		if u["id"] != float64(2) || u["name"] != "Review" {
			t.Fatalf("signed in as %v", u)
		}
		b.want(200, "GET", "/api/auth/me", "")
		list := admin.want(200, "GET", "/api/auth/access-codes", "")["access_codes"].([]any)
		ac := list[0].(map[string]any)
		if ac["last_used_at"] == nil || ac["uses"] != float64(1) || ac["status"] != "active" || ac["account_name"] != "Review" {
			t.Fatalf("use not recorded: %v", ac)
		}
		if _, has := ac["code"]; has {
			t.Fatal("list exposes codes")
		}
	})

	t.Run("wrong name, wrong code, generic answer", func(t *testing.T) {
		code, _ := admin.accessCode(`{"user_id":2}`)
		for _, body := range []string{codeBody("Admin", code), codeBody("Review", code+"x"), codeBody("Nobody", "nope"), codeBody("", code)} {
			w := e.browser().do("POST", "/api/auth/code", body)
			if w.Code != 401 || !strings.Contains(w.Body.String(), msgLoginFailed) {
				t.Fatalf("%s: %d %s", body, w.Code, w.Body)
			}
		}
	})

	t.Run("revoked", func(t *testing.T) {
		code, id := admin.accessCode(`{"user_id":2}`)
		admin.want(204, "DELETE", fmt.Sprintf("/api/auth/access-codes/%d", int(id)), "")
		e.browser().want(401, "POST", "/api/auth/code", codeBody("Review", code))
		admin.want(204, "DELETE", fmt.Sprintf("/api/auth/access-codes/%d", int(id)), "") // idempotent
		admin.want(404, "DELETE", "/api/auth/access-codes/999", "")
	})

	t.Run("expiry", func(t *testing.T) {
		code, _ := admin.accessCode(`{"user_id":2,"expires_in_days":1}`)
		e.browser().want(200, "POST", "/api/auth/code", codeBody("Review", code))
		e.advance(24*time.Hour + time.Second)
		defer e.advance(-24*time.Hour - time.Second)
		e.browser().want(401, "POST", "/api/auth/code", codeBody("Review", code))
	})

	t.Run("hashed at rest and never logged", func(t *testing.T) {
		code, _ := admin.accessCode(`{"user_id":2}`)
		if _, err := e.store.AccessCodeByHash(context.Background(), code); err == nil {
			t.Fatal("code stored under its plain value")
		}
		if _, err := e.store.AccessCodeByHash(context.Background(), hashToken(code)); err != nil {
			t.Fatal("code not stored under its hash")
		}
		e.browser().want(200, "POST", "/api/auth/code", codeBody("Review", code))
		if strings.Contains(e.logs.String(), code) {
			t.Fatal("code was logged")
		}
	})

	t.Run("a code for a new account creates it once", func(t *testing.T) {
		code, _ := admin.accessCode(`{"name":"appreview"}`)
		b := e.browser()
		u := userOf(t, b.want(200, "POST", "/api/auth/code", codeBody("AppReview", code)))
		if u["name"] != "appreview" || u["is_admin"] != false {
			t.Fatalf("created %v", u)
		}
		again := userOf(t, e.browser().want(200, "POST", "/api/auth/code", codeBody("appreview", code)))
		if again["id"] != u["id"] {
			t.Fatalf("second use made another account: %v vs %v", again, u)
		}
	})

	t.Run("a code for a new account stands in for an invite", func(t *testing.T) {
		code, _ := admin.accessCode(`{"name":"Newcomer"}`)
		b := e.browser()
		b.register(`{"access_code":"` + code + `"}`)
		u := userOf(t, b.want(200, "GET", "/api/auth/me", ""))
		if u["name"] != "Newcomer" {
			t.Fatalf("registered %v", u)
		}
		// Bound now: it no longer allows a registration, but signs in.
		e.browser().want(403, "POST", "/api/auth/register/begin", `{"access_code":"`+code+`"}`)
		e.browser().want(200, "POST", "/api/auth/code", codeBody("Newcomer", code))
	})

	t.Run("admin only and validated", func(t *testing.T) {
		b := e.browser()
		b.want(200, "POST", "/api/auth/code", codeBody("Review", func() string { c, _ := admin.accessCode(`{"user_id":2}`); return c }()))
		b.want(403, "POST", "/api/auth/access-codes", `{"user_id":2}`)
		b.want(403, "GET", "/api/auth/access-codes", "")
		b.want(403, "DELETE", "/api/auth/access-codes/1", "")
		e.browser().want(401, "GET", "/api/auth/access-codes", "")
		admin.want(400, "POST", "/api/auth/access-codes", `{}`)
		admin.want(400, "POST", "/api/auth/access-codes", `{"user_id":2,"name":"x"}`)
		admin.want(400, "POST", "/api/auth/access-codes", `{"user_id":2,"expires_in_days":-1}`)
		admin.want(404, "POST", "/api/auth/access-codes", `{"user_id":99}`)
	})
}

func TestAccessCodeRateLimit(t *testing.T) {
	e := newEnv(t, nil)
	admin, _ := e.bootstrap()
	code, _ := admin.accessCode(`{"user_id":1}`)

	from := func(ip, body string) int {
		r := httptest.NewRequest("POST", "/api/auth/code", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = ip + ":1234"
		w := httptest.NewRecorder()
		e.mux.ServeHTTP(w, r)
		return w.Code
	}

	t.Run("per address", func(t *testing.T) {
		for i := 0; i < codeFailsPerIP; i++ {
			if c := from("203.0.113.1", codeBody(fmt.Sprintf("guess%d", i), "wrong")); c != 401 {
				t.Fatalf("attempt %d: %d", i, c)
			}
		}
		// Even the right code is refused from that address now.
		if c := from("203.0.113.1", codeBody("Admin", code)); c != 429 {
			t.Fatalf("after %d failures: %d", codeFailsPerIP, c)
		}
		if c := from("203.0.113.2", codeBody("Admin", code)); c != 200 {
			t.Fatalf("other address: %d", c)
		}
		e.advance(codeFailWindow)
		if c := from("203.0.113.1", codeBody("Admin", code)); c != 200 {
			t.Fatalf("after the window: %d", c)
		}
	})

	t.Run("per account name", func(t *testing.T) {
		for i := 0; i < codeFailsPerKey; i++ {
			from(fmt.Sprintf("198.51.100.%d", i+1), codeBody("Target", "wrong"))
		}
		if c := from("198.51.100.200", codeBody("target", "wrong")); c != 429 {
			t.Fatalf("name not limited: %d", c)
		}
	})

	t.Run("behind the proxy, the forwarded address counts", func(t *testing.T) {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "172.18.0.2:5555"
		r.Header.Set("X-Forwarded-For", "1.2.3.4, 192.0.2.9")
		if ip := clientIP(r); ip != "192.0.2.9" {
			t.Fatalf("clientIP = %s", ip)
		}
		r.RemoteAddr = "100.101.102.103:5555" // a proxy on another network: not trusted by default
		r.Header.Set("X-Real-IP", "203.0.113.7")
		if ip := clientIP(r); ip != "100.101.102.103" {
			t.Fatalf("untrusted proxy: clientIP = %s", ip)
		}
		p, err := ParseTrustedProxies("100.64.0.0/10, 10.0.0.5")
		if err != nil || len(p) != 2 {
			t.Fatalf("parse: %v %v", p, err)
		}
		SetTrustedProxies(p)
		defer SetTrustedProxies(DefaultTrustedProxies())
		if ip := clientIP(r); ip != "203.0.113.7" {
			t.Fatalf("configured proxy: clientIP = %s", ip)
		}
		r.RemoteAddr = "172.18.0.2:5555" // no longer in the list
		if ip := clientIP(r); ip != "172.18.0.2" {
			t.Fatalf("clientIP = %s", ip)
		}
		if _, err := ParseTrustedProxies("nonsense"); err == nil {
			t.Fatal("bad value accepted")
		}
		if p, _ := ParseTrustedProxies("none"); len(p) != 0 {
			t.Fatal("none")
		}
		r.RemoteAddr = "192.0.2.50:5555" // public: headers are not trusted
		if ip := clientIP(r); ip != "192.0.2.50" {
			t.Fatalf("clientIP = %s", ip)
		}
	})
}

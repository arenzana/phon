// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// app is the native app: no Origin, no cookie jar, a bearer device key.
func (e *env) app() *browser {
	b := e.browser()
	b.origin = ""
	return b
}

func (b *browser) redeem(body string) map[string]any {
	b.e.t.Helper()
	out := b.want(200, "POST", "/api/auth/device", body)
	if key, _ := out["device_key"].(string); key != "" {
		b.bearer = key
	}
	return out
}

func devicesOf(b *browser) []map[string]any {
	var out []map[string]any
	for _, d := range b.want(200, "GET", "/api/auth/devices", "")["devices"].([]any) {
		out = append(out, d.(map[string]any))
	}
	return out
}

func TestDeviceKeys(t *testing.T) {
	e := newEnv(t, nil)
	admin, _ := e.bootstrap()

	// An invite makes a new account with a device key and no passkey.
	phone := e.app()
	out := phone.redeem(fmt.Sprintf(`{"code":%q,"name":"Ana","device_name":"Ana's iPhone"}`, admin.invite()))
	if u := userOf(t, out); u["name"] != "Ana" || u["is_admin"] != false {
		t.Fatalf("invite user %v", u)
	}
	if !strings.HasPrefix(phone.bearer, deviceKeyPrefix) || phone.cookie != "" {
		t.Fatalf("device key %q, cookie %q", phone.bearer, phone.cookie)
	}
	if d := out["device"].(map[string]any); d["name"] != "Ana's iPhone" || d["via"] != "invite" || d["kind"] != "device" {
		t.Fatalf("device %v", d)
	}
	phone.want(200, "GET", "/api/auth/me", "")

	t.Run("an invite works once and needs a name", func(t *testing.T) {
		inv := admin.invite()
		e.app().want(400, "POST", "/api/auth/device", fmt.Sprintf(`{"code":%q}`, inv))
		e.app().redeem(fmt.Sprintf(`{"code":%q,"name":"Bo"}`, inv))
		e.app().want(401, "POST", "/api/auth/device", fmt.Sprintf(`{"code":%q,"name":"Bo"}`, inv))
	})

	t.Run("device keys outlive browser sessions", func(t *testing.T) {
		e.advance(200 * 24 * time.Hour)
		defer e.advance(-200 * 24 * time.Hour)
		phone.want(200, "GET", "/api/auth/me", "")
	})

	t.Run("link a device, in a browser", func(t *testing.T) {
		code := phone.want(201, "POST", "/api/auth/devices/link", `{}`)["code"].(string)
		if len(code) != linkCodeLen+1 || code[3] != ' ' || strings.ContainsAny(code, "01OILU") {
			t.Fatalf("link code %q", code)
		}
		web := e.browser()
		typed := strings.ToLower(strings.ReplaceAll(code, " ", ""))
		out := web.redeem(fmt.Sprintf(`{"code":%q,"cookie":true}`, typed))
		if _, has := out["device_key"]; has || web.cookie == "" || web.lastCookie.MaxAge < 300*24*3600 {
			t.Fatalf("browser redemption: %v, cookie %v", out, web.lastCookie)
		}
		if u := userOf(t, web.want(200, "GET", "/api/auth/me", "")); u["name"] != "Ana" {
			t.Fatalf("linked as %v", u)
		}
		e.app().want(401, "POST", "/api/auth/device", fmt.Sprintf(`{"code":%q}`, code)) // once only
	})

	t.Run("a new link code ends the last one", func(t *testing.T) {
		first := phone.want(201, "POST", "/api/auth/devices/link", `{}`)["code"].(string)
		second := phone.want(201, "POST", "/api/auth/devices/link", `{}`)["code"].(string)
		e.app().want(401, "POST", "/api/auth/device", fmt.Sprintf(`{"code":%q}`, first))
		e.app().redeem(fmt.Sprintf(`{"code":%q}`, second))
	})

	t.Run("link codes expire", func(t *testing.T) {
		code := phone.want(201, "POST", "/api/auth/devices/link", `{}`)["code"].(string)
		e.advance(linkCodeTTL + time.Second)
		defer e.advance(-linkCodeTTL - time.Second)
		e.app().want(401, "POST", "/api/auth/device", fmt.Sprintf(`{"code":%q}`, code))
	})

	t.Run("list, rename, revoke", func(t *testing.T) {
		ds := devicesOf(phone)
		if len(ds) < 2 {
			t.Fatalf("devices %v", ds)
		}
		var mine, other map[string]any
		for _, d := range ds {
			if d["current"] == true {
				mine = d
			} else if other == nil {
				other = d
			}
		}
		if mine == nil || other == nil || mine["name"] != "Ana's iPhone" {
			t.Fatalf("devices %v", ds)
		}
		id := int(other["id"].(float64))
		phone.want(204, "PATCH", fmt.Sprintf("/api/auth/devices/%d", id), `{"name":"Kitchen browser"}`)
		admin.want(404, "DELETE", fmt.Sprintf("/api/auth/devices/%d", id), "") // not the admin's
		phone.want(204, "DELETE", fmt.Sprintf("/api/auth/devices/%d", id), "")
		if len(devicesOf(phone)) != len(ds)-1 {
			t.Fatal("revoked device still listed")
		}
		// Revoking yourself signs you out.
		phone.want(204, "DELETE", fmt.Sprintf("/api/auth/devices/%d", int(mine["id"].(float64))), "")
		phone.want(401, "GET", "/api/auth/me", "")
	})

	t.Run("recovery code from an admin", func(t *testing.T) {
		e.app().want(401, "POST", "/api/auth/recovery-codes", `{"user_id":2}`)
		other := e.app()
		other.redeem(fmt.Sprintf(`{"code":%q,"name":"Cy"}`, admin.invite()))
		other.want(403, "POST", "/api/auth/recovery-codes", `{"user_id":2}`)
		admin.want(404, "POST", "/api/auth/recovery-codes", `{"user_id":99}`)
		out := admin.want(201, "POST", "/api/auth/recovery-codes", `{"user_id":2}`)
		if out["kind"] != "recovery" {
			t.Fatalf("recovery %v", out)
		}
		lost := e.app()
		lost.redeem(fmt.Sprintf(`{"code":%q,"device_name":"New phone"}`, out["code"]))
		if u := userOf(t, lost.want(200, "GET", "/api/auth/me", "")); u["name"] != "Ana" {
			t.Fatalf("recovered %v", u)
		}
	})

	t.Run("access codes redeem too", func(t *testing.T) {
		code, _ := admin.accessCode(`{"name":"appreview"}`)
		e.app().want(401, "POST", "/api/auth/device", fmt.Sprintf(`{"code":%q,"username":"someone"}`, code))
		a := e.app()
		a.redeem(fmt.Sprintf(`{"code":%q,"username":"AppReview"}`, code))
		a.want(200, "GET", "/api/auth/me", "")
		b := e.app() // still reusable, unlike one-time codes
		b.redeem(fmt.Sprintf(`{"code":%q,"username":"appreview"}`, code))
	})

	t.Run("a wrong bearer key does not touch the cookie", func(t *testing.T) {
		b := e.browser()
		b.bearer = deviceKeyPrefix + "nope"
		b.want(401, "GET", "/api/auth/me", "")
	})

	t.Run("rate limited", func(t *testing.T) {
		b := e.app()
		for i := 0; i < codeFailsPerIP; i++ {
			b.do("POST", "/api/auth/device", `{"code":"XXXXX-XXXXX"}`)
		}
		b.want(429, "POST", "/api/auth/device", `{"code":"XXXXX-XXXXX"}`)
	})
}

func TestShortCodes(t *testing.T) {
	for i := 0; i < 200; i++ {
		c := newShortCode()
		if normalizeShortCode(strings.ToLower(c)) != strings.ReplaceAll(c, "-", "") {
			t.Fatalf("%q does not survive typing", c)
		}
	}
	if normalizeShortCode("o1-il o") != "01110" {
		t.Fatal(normalizeShortCode("o1-il o"))
	}
}

func TestLinkCodes(t *testing.T) {
	seen := map[byte]int{}
	for i := 0; i < 3000; i++ {
		c := newLinkCode()
		if len(c) != 7 || c[3] != ' ' {
			t.Fatalf("%q", c)
		}
		n := normalizeShortCode(strings.ToLower(c))
		if len(n) != linkCodeLen || n != strings.ReplaceAll(c, " ", "") {
			t.Fatalf("%q normalises to %q", c, n)
		}
		for j := 0; j < len(n); j++ {
			seen[n[j]]++
		}
	}
	if len(seen) != len(linkAlphabet) {
		t.Fatalf("alphabet used: %d of %d", len(seen), len(linkAlphabet))
	}
}

// Guesses at 6-character codes are limited server-wide, not only per address.
func TestLinkCodeLimits(t *testing.T) {
	e := newEnv(t, nil)
	admin, _ := e.bootstrap()
	phone := e.app()
	phone.redeem(fmt.Sprintf(`{"code":%q,"name":"Ana"}`, admin.invite()))
	code := phone.want(201, "POST", "/api/auth/devices/link", `{}`)["code"].(string)
	// Many addresses guessing: nobody is blocked but each guessing address.
	for i := 0; i < 80; i++ {
		b := e.app()
		b.remote = fmt.Sprintf("198.51.100.%d:1234", i+1)
		b.want(401, "POST", "/api/auth/device", `{"code":"ZZZ ZZZ"}`)
	}
	ok := e.app()
	ok.remote = "203.0.113.9:1234"
	ok.redeem(fmt.Sprintf(`{"code":%q}`, code)) // the real code still works
	// One address: ten misses, then refused. An IPv6 /64 counts as one.
	for i := 0; i < codeFailsPerIP; i++ {
		b := e.app()
		b.remote = fmt.Sprintf("[2001:db8:1:2::%x]:1234", i+1)
		b.want(401, "POST", "/api/auth/device", `{"code":"ZZZ ZZZ"}`)
	}
	b := e.app()
	b.remote = "[2001:db8:1:2:ffff::1]:1234"
	b.want(429, "POST", "/api/auth/device", `{"code":"ZZZ ZZZ"}`)
}

func TestCeremonyStartsLimited(t *testing.T) {
	e := newEnv(t, nil)
	e.bootstrap()
	for i := 0; i < beginsPerIP; i++ {
		b := e.app()
		b.remote = "198.51.100.7:1234"
		b.want(200, "POST", "/api/auth/login/begin", `{}`)
	}
	b := e.app()
	b.remote = "198.51.100.7:1234"
	b.want(429, "POST", "/api/auth/login/begin", `{}`)
	other := e.app()
	other.remote = "198.51.100.8:1234"
	other.want(200, "POST", "/api/auth/login/begin", `{}`)
}

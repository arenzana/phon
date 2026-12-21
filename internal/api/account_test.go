// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"phon/internal/events"
	"phon/internal/store"
)

func TestDeleteMe(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.st.CreateUser("alice", false)
	if code := e.do(alice, "DELETE", "/api/me", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if _, err := e.st.User(alice); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("account still there: %v", err)
	}
	if code := e.do(0, "DELETE", "/api/me", nil, nil); code != 401 {
		t.Fatalf("anonymous delete: %d", code)
	}

	// the only admin is refused with a clear message
	req, _ := http.NewRequest("DELETE", e.srv.URL+"/api/me", nil)
	req.Header.Set("X-User", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 409 || !strings.Contains(string(body), "only admin") {
		t.Fatalf("last admin: %d %s", res.StatusCode, body)
	}
	// with a second admin it works
	bob, _ := e.st.CreateUser("bob", true)
	if code := e.do(e.admin, "DELETE", "/api/me", nil, nil); code != 204 {
		t.Fatalf("admin with another admin: %d", code)
	}
	if code := e.do(bob, "DELETE", "/api/me", nil, nil); code != 409 {
		t.Fatalf("now bob is the last admin: %d", code)
	}
}

func TestDeleteDemoAccountResetsIt(t *testing.T) {
	st, err := store.Open(t.TempDir()+"/w.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	demo, _ := st.CreateUser("appreview", false)
	resets := 0
	s := &Server{Store: st, Hub: events.NewHub(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		UserID:    func(*http.Request) (int64, bool) { return demo, true },
		IsDemo:    func(id int64) bool { return id == demo },
		ResetDemo: func() error { resets++; return nil },
	}
	mux := http.NewServeMux()
	s.Routes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("DELETE", "/api/me", nil))
	if w.Code != 204 || resets != 1 {
		t.Fatalf("demo delete: %d, %d resets", w.Code, resets)
	}
	if _, err := st.User(demo); err != nil {
		t.Fatalf("demo account deleted: %v", err)
	}
}

func TestPrivacyPage(t *testing.T) {
	w := httptest.NewRecorder()
	Privacy(func() string { return "Ada" })(w, httptest.NewRequest("GET", "/privacy", nil))
	body := w.Body.String()
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("privacy: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	for _, want := range []string{"<title>Phon privacy policy</title>", "account name", "passkeys", "positions", "AI", "No advertising", "No selling", "Delete account", "Ada"} {
		if !strings.Contains(body, want) {
			t.Errorf("privacy page lacks %q", want)
		}
	}
	if strings.Contains(body, "<script") || strings.Contains(body, "@") && strings.Contains(body, "mailto:") {
		t.Error("privacy page has scripts or an email address")
	}
	if p := privacyPage(""); strings.Contains(p, "Ada") || strings.Contains(p, "{{") {
		t.Error("a server with no admin yet names Ada or shows a placeholder")
	}
	if p := privacyPage("<b>Ana</b>"); !strings.Contains(p, "run by &lt;b&gt;Ana&lt;/b&gt;") {
		t.Error("operator name not escaped")
	}
}

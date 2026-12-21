// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSameSite(t *testing.T) {
	h := sameSite([]string{"https://w.example"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for _, c := range []struct {
		method, path, origin, xw string
		want                     int
	}{
		{"GET", "/api/me", "", "", 200},
		{"POST", "/api/positions", "https://w.example", "1", 200},
		{"POST", "/api/positions", "https://w.example", "", 403},
		{"POST", "/api/positions", "https://evil.example", "1", 403},
		// sendBeacon: no custom headers, our own Origin.
		{"POST", "/api/debug/events", "https://w.example", "", 200},
		{"POST", "/api/debug/events", "", "", 403},
		{"POST", "/api/debug/events", "https://evil.example", "", 403},
	} {
		r := httptest.NewRequest(c.method, c.path, nil)
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		if c.xw != "" {
			r.Header.Set("X-Wilco", c.xw)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s %s origin=%q x=%q: %d, want %d", c.method, c.path, c.origin, c.xw, w.Code, c.want)
		}
	}
}

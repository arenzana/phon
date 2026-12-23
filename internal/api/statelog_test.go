// SPDX-License-Identifier: AGPL-3.0-or-later
package api

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientKind(t *testing.T) {
	for _, c := range []struct {
		ua, hdr, val, want string
	}{
		{"Phon/0.1.0 (298) iPadOS 27.2.1 iPad14,3 native", "", "", "native"},
		{"Wilco/0.1.0 (261) iPadOS 27.2.1 iPad14,3 native", "", "", "native"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", "", "", "web"},
		{"Mozilla/5.0 (Macintosh)", "Phon-Effects", "device", "native"},
		{"", "X-Phon-Client", "native", "native"},
	} {
		r := httptest.NewRequest("PUT", "/api/episodes/1/state", nil)
		r.Header.Set("User-Agent", c.ua)
		if c.hdr != "" {
			r.Header.Set(c.hdr, c.val)
		}
		if got := clientKind(r); got != c.want {
			t.Errorf("%q %s=%s: %s, want %s", c.ua, c.hdr, c.val, got, c.want)
		}
	}
}

func TestLogStateChange(t *testing.T) {
	var buf bytes.Buffer
	s := &Server{Log: slog.New(slog.NewTextHandler(&buf, nil))}
	r := httptest.NewRequest("PUT", "/api/episodes/16057/state?token=secret", nil)
	r.Header.Set("Phon-Device", "656674ae-d0ef-4402-a1f5-8c2374025557")
	r.Header.Set("User-Agent", "Phon/0.1.0 (298) iPadOS 27.2.1 iPad14,3 native")
	r.Header.Set("Cookie", "phon_session=abc")
	s.logStateChange(r, 1, 16057, "queued", "none", "PUT /api/episodes/{id}/state")
	line := buf.String()
	for _, want := range []string{`msg="episode state"`, "user=1", "episode=16057", "from=queued", "to=none",
		"device=656674ae-d0ef-4402-a1f5-8c2374025557", "client=native", `source="PUT /api/episodes/{id}/state"`, "iPad14,3"} {
		if !strings.Contains(line, want) {
			t.Errorf("missing %q in %s", want, line)
		}
	}
	for _, never := range []string{"secret", "phon_session", "abc"} {
		if strings.Contains(line, never) {
			t.Errorf("logged %q: %s", never, line)
		}
	}
}

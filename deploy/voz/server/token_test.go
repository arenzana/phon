// SPDX-License-Identifier: MIT

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireToken(t *testing.T) {
	ok := func(rw http.ResponseWriter, r *http.Request) { rw.WriteHeader(204) }
	for _, c := range []struct {
		token, header string
		want          int
	}{
		{"", "", 204},
		{"s3cret", "", 401},
		{"s3cret", "Bearer nope", 401},
		{"s3cret", "s3cret", 401},
		{"s3cret", "Bearer s3cret", 204},
	} {
		r := httptest.NewRequest("POST", "/v1/audio/transcriptions", nil)
		if c.header != "" {
			r.Header.Set("Authorization", c.header)
		}
		w := httptest.NewRecorder()
		requireToken(c.token, ok)(w, r)
		if w.Code != c.want {
			t.Errorf("token %q header %q: %d, want %d", c.token, c.header, w.Code, c.want)
		}
	}
}

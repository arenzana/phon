// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// These tests talk only to httptest servers on the loopback interface.

const tinyFeed = `<?xml version="1.0"?><rss version="2.0"><channel><title>Tiny</title>` +
	`<item><title>One</title><guid>1</guid></item></channel></rss>`

func gz(s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write([]byte(s))
	w.Close()
	return b.Bytes()
}

func TestFetchOKAndConditional(t *testing.T) {
	var gotUA, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA, gotAccept = r.UserAgent(), r.Header.Get("Accept")
		if r.Header.Get("If-None-Match") == `"v1"` || r.Header.Get("If-Modified-Since") == "Wed, 21 Oct 2015 07:28:00 GMT" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
		w.Header().Set("Content-Type", "application/rss+xml")
		w.Write([]byte(tinyFeed))
	}))
	defer srv.Close()

	var f Fetcher
	res, err := f.Fetch(context.Background(), srv.URL+"/feed.xml?token=s3cr3t", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if res.NotModified || res.Feed == nil || res.Feed.Title != "Tiny" || len(res.Feed.Items) != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	eq(t, "etag", res.ETag, `"v1"`)
	eq(t, "last modified", res.LastModified, "Wed, 21 Oct 2015 07:28:00 GMT")
	sum := sha256.Sum256([]byte(tinyFeed))
	eq(t, "content hash", res.ContentHash, hex.EncodeToString(sum[:]))
	eq(t, "moved to", res.MovedTo, "")
	eq(t, "status", res.StatusCode, 200)
	eq(t, "default user agent", gotUA, "Phon (+https://github.com/arenzana/phon)")
	if !strings.Contains(gotAccept, "application/rss+xml") {
		t.Errorf("Accept = %q", gotAccept)
	}

	// Second fetch with the validators: 304.
	res, err = f.Fetch(context.Background(), srv.URL+"/feed.xml", res.ETag, res.LastModified)
	if err != nil {
		t.Fatal(err)
	}
	if !res.NotModified || res.Feed != nil {
		t.Fatalf("want NotModified, got %+v", res)
	}
	eq(t, "etag kept on 304", res.ETag, `"v1"`)
	eq(t, "last modified kept on 304", res.LastModified, "Wed, 21 Oct 2015 07:28:00 GMT")

	// Last-Modified alone also works.
	res, err = f.Fetch(context.Background(), srv.URL, "", "Wed, 21 Oct 2015 07:28:00 GMT")
	if err != nil || !res.NotModified {
		t.Fatalf("If-Modified-Since: %+v, %v", res, err)
	}

	// Custom User-Agent.
	f.UserAgent = "Custom/9"
	if _, err := f.Fetch(context.Background(), srv.URL, "", ""); err != nil {
		t.Fatal(err)
	}
	eq(t, "custom user agent", gotUA, "Custom/9")
}

func TestFetchGzip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/negotiated": // normal: the transport asked for gzip and undoes it
			if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				t.Errorf("no gzip in Accept-Encoding: %q", r.Header.Get("Accept-Encoding"))
			}
			w.Header().Set("Content-Encoding", "gzip")
			w.Write(gz(tinyFeed))
		case "/raw": // a .gz file served with no Content-Encoding
			w.Header().Set("Content-Type", "application/x-gzip")
			w.Write(gz(tinyFeed))
		case "/bomb":
			w.Write(gz(strings.Repeat(" ", 1<<20) + tinyFeed))
		}
	}))
	defer srv.Close()

	sum := sha256.Sum256([]byte(tinyFeed))
	want := hex.EncodeToString(sum[:])
	f := Fetcher{MaxBytes: 64 << 10}
	for _, path := range []string{"/negotiated", "/raw"} {
		res, err := f.Fetch(context.Background(), srv.URL+path, "", "")
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		eq(t, path+" title", res.Feed.Title, "Tiny")
		eq(t, path+" hash is of the decoded body", res.ContentHash, want)
	}
	// The cap applies to the decompressed size too.
	if _, err := f.Fetch(context.Background(), srv.URL+"/bomb", "", ""); !errors.Is(err, ErrTooLarge) {
		t.Errorf("gzip bomb: err = %v, want ErrTooLarge", err)
	}
}

func TestFetchTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(tinyFeed + strings.Repeat(" ", 2000)))
	}))
	defer srv.Close()
	f := Fetcher{MaxBytes: 1000}
	res, err := f.Fetch(context.Background(), srv.URL, "", "")
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if res == nil || res.Feed != nil {
		t.Errorf("result = %+v", res)
	}
	f.MaxBytes = int64(len(tinyFeed) + 2000) // exactly at the cap is fine
	if _, err := f.Fetch(context.Background(), srv.URL, "", ""); err != nil {
		t.Errorf("at the cap: %v", err)
	}
}

func TestFetchRedirects(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/perm301":
			http.Redirect(w, r, "/final?token=new", http.StatusMovedPermanently)
		case "/perm308":
			w.Header().Set("Location", srv.URL+"/perm301") // absolute, then chained
			w.WriteHeader(http.StatusPermanentRedirect)
		case "/temp302":
			http.Redirect(w, r, "/final", http.StatusFound)
		case "/temp307":
			http.Redirect(w, r, "/final", http.StatusTemporaryRedirect)
		case "/perm-then-temp":
			http.Redirect(w, r, "/temp302", http.StatusMovedPermanently)
		case "/temp-then-perm":
			http.Redirect(w, r, "/perm301", http.StatusFound)
		case "/perm-to-304":
			http.Redirect(w, r, "/unchanged", http.StatusMovedPermanently)
		case "/perm-to-404":
			http.Redirect(w, r, "/missing", http.StatusMovedPermanently)
		case "/unchanged":
			if r.Header.Get("If-None-Match") != `"e"` {
				t.Errorf("validators not re-sent after redirect")
			}
			w.WriteHeader(http.StatusNotModified)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/nowhere":
			w.WriteHeader(http.StatusFound)
		case "/to-file":
			w.Header().Set("Location", "file:///etc/passwd")
			w.WriteHeader(http.StatusFound)
		case "/final":
			w.Write([]byte(tinyFeed))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var f Fetcher
	tests := []struct {
		path, movedTo string
		wantErr       bool
	}{
		{"/perm301", srv.URL + "/final?token=new", false},
		{"/perm308", srv.URL + "/final?token=new", false},
		{"/temp302", "", false},
		{"/temp307", "", false},
		{"/perm-then-temp", srv.URL + "/temp302", false}, // only the permanent part of the chain
		{"/temp-then-perm", "", false},
		{"/perm-to-304", srv.URL + "/unchanged", false},
		{"/perm-to-404", "", true},
		{"/loop", "", true},
		{"/nowhere", "", true},
		{"/to-file", "", true},
	}
	for _, tc := range tests {
		res, err := f.Fetch(context.Background(), srv.URL+tc.path, `"e"`, "")
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tc.path, err, tc.wantErr)
			continue
		}
		moved := ""
		if res != nil {
			moved = res.MovedTo
		}
		if moved != tc.movedTo {
			t.Errorf("%s: MovedTo = %q, want %q", tc.path, moved, tc.movedTo)
		}
	}
}

func TestFetchStatusAndRetryAfter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/429":
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/503":
			w.Header().Set("Retry-After", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/410":
			w.WriteHeader(http.StatusGone)
		case "/html":
			w.Write([]byte("<html><body>Please log in</body></html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var f Fetcher
	var se *StatusError

	res, err := f.Fetch(context.Background(), srv.URL+"/429?token=s3cr3t", "", "")
	if !errors.As(err, &se) || se.Code != 429 || res == nil || res.RetryAfter != 120*time.Second || res.StatusCode != 429 {
		t.Errorf("429: res = %+v, err = %v", res, err)
	}
	res, err = f.Fetch(context.Background(), srv.URL+"/503", "", "")
	if !errors.As(err, &se) || se.Code != 503 || res == nil || res.RetryAfter < 59*time.Minute || res.RetryAfter > time.Hour {
		t.Errorf("503: res = %+v, err = %v", res, err)
	}
	_, err = f.Fetch(context.Background(), srv.URL+"/410", "", "")
	if !errors.As(err, &se) || !se.Gone() {
		t.Errorf("410: err = %v", err)
	}
	_, err = f.Fetch(context.Background(), srv.URL+"/404", "", "")
	if !errors.As(err, &se) || se.Code != 404 || se.Gone() {
		t.Errorf("404: err = %v", err)
	}
	// A 200 that is not a feed: the hash is still reported.
	res, err = f.Fetch(context.Background(), srv.URL+"/html", "", "")
	if !errors.Is(err, ErrNotFeed) || res == nil || res.ContentHash == "" || res.Feed != nil {
		t.Errorf("html: res = %+v, err = %v", res, err)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		in   string
		want time.Duration
	}{
		{"", 0},
		{"120", 2 * time.Minute},
		{" 5 ", 5 * time.Second},
		{"0", 0},
		{"-10", 0},
		{"1.5", 1500 * time.Millisecond},
		{"Sat, 19 Dec 2026 12:30:00 GMT", 30 * time.Minute},
		{"Sat, 19 Dec 2026 11:00:00 GMT", 0}, // in the past
		{"99999999999", maxRetryAfter},
		{"Fri, 19 Dec 2036 12:00:00 GMT", maxRetryAfter},
		{"soon", 0},
	}
	for _, tc := range tests {
		if got := parseRetryAfter(tc.in, now); got != tc.want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// No error may reveal the token, the password or the full path.
func TestFetchErrorsAreRedacted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/members/tok-PATHSECRET/rss":
			http.NotFound(w, r)
		case "/members/tok-PATHSECRET/big":
			w.Write([]byte(strings.Repeat("x", 5000)))
		case "/members/tok-PATHSECRET/html":
			w.Write([]byte("<html></html>"))
		case "/members/tok-PATHSECRET/redir":
			http.Redirect(w, r, "/members/tok-PATHSECRET/redir?token=QUERYSECRET", http.StatusFound)
		case "/members/tok-PATHSECRET/badredir":
			w.Header().Set("Location", "gopher://user:PASSWORD@example.org/?token=QUERYSECRET")
			w.WriteHeader(http.StatusFound)
		case "/members/tok-PATHSECRET/hang":
			<-r.Context().Done()
		}
	}))
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	defer srv.Close()

	auth := strings.Replace(srv.URL, "http://", "http://user:PASSWORD@", 1)
	const q = "?token=QUERYSECRET&x=1#FRAGSECRET"
	f := Fetcher{MaxBytes: 1000}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	cases := map[string]func() error{
		"404": func() error {
			_, err := f.Fetch(context.Background(), auth+"/members/tok-PATHSECRET/rss"+q, "", "")
			return err
		},
		"too large": func() error {
			_, err := f.Fetch(context.Background(), auth+"/members/tok-PATHSECRET/big"+q, "", "")
			return err
		},
		"not a feed": func() error {
			_, err := f.Fetch(context.Background(), auth+"/members/tok-PATHSECRET/html"+q, "", "")
			return err
		},
		"redirects": func() error {
			_, err := f.Fetch(context.Background(), auth+"/members/tok-PATHSECRET/redir"+q, "", "")
			return err
		},
		"bad redirect": func() error {
			_, err := f.Fetch(context.Background(), auth+"/members/tok-PATHSECRET/badredir"+q, "", "")
			return err
		},
		"timeout": func() error { _, err := f.Fetch(ctx, auth+"/members/tok-PATHSECRET/hang"+q, "", ""); return err },
		"refused": func() error {
			_, err := f.Fetch(context.Background(), strings.Replace(closedURL, "http://", "http://user:PASSWORD@", 1)+"/members/tok-PATHSECRET/rss"+q, "", "")
			return err
		},
		"bad scheme": func() error {
			_, err := f.Fetch(context.Background(), "ftp://user:PASSWORD@example.org/tok-PATHSECRET"+q, "", "")
			return err
		},
		"unparseable": func() error {
			_, err := f.Fetch(context.Background(), "http://user:PASSWORD@[::1/tok-PATHSECRET"+q, "", "")
			return err
		},
		"control char": func() error {
			_, err := f.Fetch(context.Background(), "http://example.org/tok-PATHSECRET\x7f"+q, "", "")
			return err
		},
	}
	for name, run := range cases {
		err := run()
		if err == nil {
			t.Errorf("%s: expected an error", name)
			continue
		}
		msg := err.Error()
		for _, secret := range []string{"PATHSECRET", "QUERYSECRET", "PASSWORD", "FRAGSECRET", "token=", "user:"} {
			if strings.Contains(msg, secret) {
				t.Errorf("%s: error leaks %q: %s", name, secret, msg)
			}
		}
	}
	// Timeouts stay recognisable.
	if err := cases["timeout"](); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("timeout error = %v, want context.DeadlineExceeded", err)
	}
}

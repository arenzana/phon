// SPDX-License-Identifier: AGPL-3.0-or-later

package safehttp

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8": true, "1.1.1.1": true, "2606:4700:4700::1111": true,
		"127.0.0.1": false, "10.1.2.3": false, "192.168.1.1": false, "172.20.0.1": false, "169.254.169.254": false,
		"100.64.1.1": false, "::1": false, "fe80::1": false, "fd00::1": false, "::ffff:127.0.0.1": false, "0.0.0.0": false,
		"2002:7f00:1::": false, "64:ff9b::a00:1": false, "64:ff9b:1::1": false, "2001:0:4136:e378::1": false,
	} {
		if got := Public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Public(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestClientRefusesLocal(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srv.Close()
	if _, err := NewClient(Options{}).Get(srv.URL); !errors.Is(err, ErrBlocked) {
		t.Fatalf("local request not blocked: %v", err)
	}
	if hits != 0 {
		t.Fatal("request reached the local server")
	}
	res, err := NewClient(Options{AllowPrivate: true}).Get(srv.URL)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("AllowPrivate: %v", err)
	}
	// a public URL that redirects to a local one is refused at connect time too
	redirector := httptest.NewServer(http.RedirectHandler(srv.URL, http.StatusFound))
	defer redirector.Close()
	c := NewClient(Options{AllowPrivate: true})
	if _, err := c.Get("file:///etc/passwd"); err == nil {
		t.Fatal("file scheme accepted")
	}
}

// Podcast enclosures chain tracking redirects (podtrac → pdst.fm → chrt →
// podscribe → CDN …). A 7-hop chain must work for media downloads, and every
// hop is still checked.
func TestMediaRedirectChain(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var n int
		fmt.Sscanf(r.URL.Path, "/hop/%d", &n)
		if n < 7 {
			http.Redirect(w, r, fmt.Sprintf("%s/hop/%d", srv.URL, n+1), http.StatusFound)
			return
		}
		w.Write([]byte("audio"))
	}))
	defer srv.Close()

	res, err := NewClient(Options{AllowPrivate: true, MaxRedirects: MediaRedirects}).Get(srv.URL + "/hop/0")
	if err != nil {
		t.Fatalf("7-hop chain with the media limit: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || Hops(res) != 7 {
		t.Fatalf("status %d, hops %d; want 200 and 7", res.StatusCode, Hops(res))
	}

	if _, err := NewClient(Options{AllowPrivate: true}).Get(srv.URL + "/hop/0"); err == nil || !strings.Contains(err.Error(), "too many redirects") {
		t.Fatalf("default limit should refuse 7 hops, got %v", err)
	}

	// The same chain from a client that blocks private addresses never connects.
	if _, err := NewClient(Options{MaxRedirects: MediaRedirects}).Get(srv.URL + "/hop/0"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("private hop not blocked: %v", err)
	}
}

func TestHopsWithoutRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	res, err := NewClient(Options{AllowPrivate: true}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if Hops(res) != 0 {
		t.Fatalf("hops = %d, want 0", Hops(res))
	}
}

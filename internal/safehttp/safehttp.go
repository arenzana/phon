// SPDX-License-Identifier: AGPL-3.0-or-later

// Package safehttp builds the HTTP client Phon uses for URLs that come from
// users and feeds (feeds, artwork, enclosures, transcripts). Such a URL must
// never reach the server's own network: the dialer refuses loopback, private,
// link-local and other non-public addresses, checked on the resolved IP at
// connect time so DNS tricks and redirects cannot get round it.
package safehttp

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// ErrBlocked is returned (wrapped) when a request targets a non-public address.
var ErrBlocked = errors.New("address not allowed")

var blocked = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
		"224.0.0.0/4", "240.0.0.0/4",
		"::/128", "::1/128", "64:ff9b::/96", "64:ff9b:1::/48", "2002::/16", "2001::/32", "fc00::/7", "fe80::/10", "ff00::/8", "2001:db8::/32",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// Public reports whether an address is on the public internet.
func Public(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

// Options tune the client.
type Options struct {
	AllowPrivate bool          // tests and development only
	Timeout      time.Duration // whole request; 0 = none (use a context for long downloads)
	MaxRedirects int           // 0 = DefaultRedirects. Media enclosures chain tracking prefixes and need more.
}

// DefaultRedirects is the redirect limit when Options.MaxRedirects is 0.
const DefaultRedirects = 5

// MediaRedirects suits podcast enclosures, which often pass through several
// tracking prefixes (podtrac → pdst.fm → chrt → podscribe → the CDN) before
// the file. Every hop is still checked at connect time.
const MediaRedirects = 15

// Hops counts the redirects that led to a response.
func Hops(res *http.Response) int {
	n := 0
	for r := res.Request; r != nil && r.Response != nil; r = r.Response.Request {
		n++
	}
	return n
}

// NewClient returns a client that only connects to public addresses, follows
// at most Options.MaxRedirects redirects (5 by default), and only speaks http
// and https.
func NewClient(o Options) *http.Client {
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	if !o.AllowPrivate {
		dialer.Control = func(network, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrBlocked, err)
			}
			if !Public(ap.Addr()) {
				return fmt.Errorf("%w: %s", ErrBlocked, ap.Addr())
			}
			return nil
		}
	}
	maxRedirects := o.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = DefaultRedirects
	}
	tr := &http.Transport{
		Proxy:                 nil, // never through a proxy: the check above must see the real address
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          50,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   o.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("too many redirects (more than %d)", maxRedirects)
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("%w: scheme %q", ErrBlocked, req.URL.Scheme)
			}
			return nil
		},
	}
}

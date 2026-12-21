// SPDX-License-Identifier: AGPL-3.0-or-later

package feed

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	useragent "phon/internal/ua"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultMaxBytes caps a feed body when Fetcher.MaxBytes is zero.
	DefaultMaxBytes = 20 << 20

	maxRedirects  = 10
	maxRetryAfter = 30 * 24 * time.Hour
)

// ErrTooLarge is returned when a feed body exceeds Fetcher.MaxBytes.
var ErrTooLarge = errors.New("feed: body too large")

// StatusError is returned for an HTTP status other than 200 and 304. URL is
// already redacted.
type StatusError struct {
	Code int
	URL  string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("feed: GET %s: HTTP %d", e.URL, e.Code)
}

// Gone reports a 410: the publisher says the feed is permanently removed.
func (e *StatusError) Gone() bool { return e.Code == http.StatusGone }

// Fetcher downloads feeds. The zero value is ready to use.
type Fetcher struct {
	Client    *http.Client // nil: a client with a 60 s timeout
	UserAgent string       // empty: ua.String()
	MaxBytes  int64        // 0: DefaultMaxBytes; applies after decompression
}

// Result is the outcome of a Fetch.
type Result struct {
	// NotModified is set on a 304; Feed is then nil and ETag / LastModified
	// repeat the validators that were sent unless the server gave new ones.
	NotModified bool
	Feed        *Feed
	// ETag and LastModified are the validators to send next time.
	ETag         string
	LastModified string
	// ContentHash is the sha256 (hex) of the decoded body. Many hosts send
	// no validators, or change them on every request, so compare this with
	// the stored hash before doing any work on the feed.
	ContentHash string
	// MovedTo is the new URL when the feed was reached through permanent
	// redirects (301 or 308) only; the subscription should be updated. It
	// may contain a private token: store it, do not log it.
	MovedTo string
	// RetryAfter is the server's Retry-After, usually with a 429 or 503.
	RetryAfter time.Duration
	// StatusCode is the final HTTP status.
	StatusCode int
}

var defaultClient = &http.Client{Timeout: 60 * time.Second}

// Fetch does a conditional GET: etag and lastModified are the validators
// kept from the previous fetch (empty the first time).
//
// Redirects are followed (10 at most). On a status other than 200 or 304 the
// error is a *StatusError and the Result is still returned, carrying
// StatusCode and RetryAfter (429 and 503). When the body arrives but cannot
// be parsed the Result is returned too, with ContentHash set, so the caller
// can avoid re-parsing the same broken body.
//
// No error from Fetch contains the URL's query string, userinfo or full
// path: see Redact.
func (f *Fetcher) Fetch(ctx context.Context, rawURL, etag, lastModified string) (*Result, error) {
	cur, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || cur.Host == "" || (cur.Scheme != "http" && cur.Scheme != "https") {
		// url.Parse errors quote the URL, so the cause is not wrapped.
		return nil, errors.New("feed: invalid feed URL")
	}

	client := *defaultClient
	if f.Client != nil {
		client = *f.Client
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ua := f.UserAgent
	if ua == "" {
		ua = useragent.String()
	}
	limit := f.MaxBytes
	if limit <= 0 {
		limit = DefaultMaxBytes
	}

	movedTo := ""
	permanent := true
	var resp *http.Response
	for hop := 0; ; hop++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cur.String(), nil)
		if err != nil {
			return nil, fmt.Errorf("feed: GET %s: invalid request", Redact(cur.String()))
		}
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Accept", "application/rss+xml, application/xml;q=0.9, text/xml;q=0.8, */*;q=0.5")
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		if lastModified != "" {
			req.Header.Set("If-Modified-Since", lastModified)
		}
		resp, err = client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("feed: GET %s: %w", Redact(cur.String()), stripURL(err))
		}
		if !isRedirect(resp.StatusCode) {
			break
		}
		loc := resp.Header.Get("Location")
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if hop >= maxRedirects {
			return nil, fmt.Errorf("feed: GET %s: too many redirects", Redact(rawURL))
		}
		next, err := cur.Parse(loc)
		if loc == "" || err != nil || (next.Scheme != "http" && next.Scheme != "https") || next.Host == "" {
			return nil, fmt.Errorf("feed: GET %s: bad redirect", Redact(cur.String()))
		}
		if next.Fragment == "" {
			next.Fragment = cur.Fragment
		}
		if permanent && (resp.StatusCode == http.StatusMovedPermanently || resp.StatusCode == http.StatusPermanentRedirect) {
			movedTo = next.String()
		} else {
			permanent = false
		}
		cur = next
	}
	defer resp.Body.Close()

	res := &Result{
		StatusCode: resp.StatusCode,
		RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
	}
	switch resp.StatusCode {
	case http.StatusNotModified:
		res.NotModified = true
		res.ETag = firstNonEmpty(resp.Header.Get("ETag"), etag)
		res.LastModified = firstNonEmpty(resp.Header.Get("Last-Modified"), lastModified)
		res.MovedTo = movedTo
		return res, nil
	case http.StatusOK:
	default:
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return res, &StatusError{Code: resp.StatusCode, URL: Redact(cur.String())}
	}

	res.ETag = resp.Header.Get("ETag")
	res.LastModified = resp.Header.Get("Last-Modified")
	res.MovedTo = movedTo

	body, err := readLimited(resp.Body, limit)
	if err != nil {
		return res, fmt.Errorf("feed: GET %s: %w", Redact(cur.String()), stripURL(err))
	}
	// net/http undoes gzip it asked for itself. Some servers gzip
	// regardless, or serve a pre-gzipped file: detect by magic number.
	if len(body) > 2 && body[0] == 0x1f && body[1] == 0x8b {
		if zr, zerr := gzip.NewReader(bytes.NewReader(body)); zerr == nil {
			plain, rerr := readLimited(zr, limit)
			if rerr != nil {
				return res, fmt.Errorf("feed: GET %s: %w", Redact(cur.String()), rerr)
			}
			body = plain
		}
	}
	sum := sha256.Sum256(body)
	res.ContentHash = hex.EncodeToString(sum[:])

	feed, err := Parse(bytes.NewReader(body))
	if err != nil {
		return res, fmt.Errorf("feed: GET %s: %w", Redact(cur.String()), err)
	}
	res.Feed = feed
	return res, nil
}

func isRedirect(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, ErrTooLarge
	}
	return body, nil
}

// stripURL unwraps *url.Error, whose message quotes the full request URL.
func stripURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err
	}
	return err
}

// parseRetryAfter reads a Retry-After header: delay seconds or an HTTP date.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	var d time.Duration
	if secs, err := strconv.ParseFloat(v, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		if secs > maxRetryAfter.Seconds() {
			return maxRetryAfter
		}
		d = time.Duration(secs * float64(time.Second))
	} else if t, err := http.ParseTime(v); err == nil {
		d = t.Sub(now)
	}
	if d < 0 {
		return 0
	}
	return min(d, maxRetryAfter)
}

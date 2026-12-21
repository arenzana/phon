// SPDX-License-Identifier: AGPL-3.0-or-later
// The relay protocol client (push.phon.fm). The relay itself is a separate,
// private project; this file is the reference for its wire format.

// Package relayclient talks to the Phon push relay (docs/SPEC.md sections 1
// and 2). It is standard library only, so a Phon server can copy it into
// internal/push as is. Device tokens never appear in its errors.
package relayclient

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"phon/internal/push/pushcrypto"
)

// DefaultBaseURL is the Phon project's relay, the only one the official app's key lives on.
const DefaultBaseURL = "https://push.phon.fm"

// MaxBatch is the most notifications the relay takes in one request.
const MaxBatch = 100

// Status is the outcome of one notification.
type Status string

const (
	Sent        Status = "sent"         // APNs accepted it
	Gone        Status = "gone"         // dead token: delete the device registration
	Retry       Status = "retry"        // temporary: retry later with backoff
	Rejected    Status = "rejected"     // the request is wrong: do not retry
	RateLimited Status = "rate_limited" // a relay limit: drop it or retry after the window
)

// Push types.
const (
	Alert      = "alert"
	Background = "background"
)

// Environments.
const (
	Production = "production"
	Sandbox    = "sandbox"
)

// Notification is one push for one device.
type Notification struct {
	Token       string               `json:"token"`           // hex APNs device token
	Topic       string               `json:"topic,omitempty"` // the app's bundle id (registration bundle_id); empty = the relay's default app
	Environment string               `json:"environment"`     // Production or Sandbox
	PushType    string               `json:"push_type"`       // Alert or Background
	Envelope    *pushcrypto.Envelope `json:"envelope,omitempty"`
	CollapseID  string               `json:"collapse_id,omitempty"`
	Expiration  int64                `json:"expiration,omitempty"` // unix seconds; 0 = relay default
}

// Result is the relay's answer for one notification.
type Result struct {
	Status     Status        `json:"status"`
	Reason     string        `json:"reason,omitempty"`
	RetryAfter time.Duration `json:"-"`
}

// Quota is the server's daily usage after a push.
type Quota struct {
	UsedToday   int `json:"used_today"`
	QuotaPerDay int `json:"quota_per_day"`
}

// Credentials identify a registered server. Keep Secret in the server's
// secret store.
type Credentials struct {
	ServerID    string `json:"server_id"`
	Secret      string `json:"secret"`
	QuotaPerDay int    `json:"quota_per_day,omitempty"`
}

// Info is GET /v1/servers/self.
type Info struct {
	ServerID    string `json:"server_id"`
	Status      string `json:"status"`
	QuotaPerDay int    `json:"quota_per_day"`
	UsedToday   int    `json:"used_today"`
	CreatedAt   int64  `json:"created_at"`
}

// Error is a whole-request failure.
type Error struct {
	StatusCode int
	Code       string // "unauthorized", "blocked", "rate_limited", "bad_request", ...
	Message    string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("relay: %d %s: %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("relay: %d %s", e.StatusCode, e.Code)
}

// Client sends to the relay as one registered server.
type Client struct {
	BaseURL   string // DefaultBaseURL when empty
	ServerID  string
	Secret    string
	HTTP      *http.Client // a 30 s client when nil
	UserAgent string       // e.g. "phon/43baa15"; no personal data
}

func (c *Client) base() string {
	if c.BaseURL == "" {
		return DefaultBaseURL
	}
	return strings.TrimRight(c.BaseURL, "/")
}

func httpClient(h *http.Client) *http.Client {
	if h == nil {
		return &http.Client{Timeout: 30 * time.Second}
	}
	return h
}

// Register creates a server registration (POST /v1/servers). name and
// contact are optional and seen only by the relay admin.
func Register(ctx context.Context, baseURL, name, contact string, hc *http.Client) (Credentials, error) {
	c := &Client{BaseURL: baseURL, HTTP: hc}
	var out Credentials
	err := c.do(ctx, http.MethodPost, "/v1/servers", map[string]string{"name": name, "contact": contact}, &out, false)
	return out, err
}

// Self returns the registration's status and usage.
func (c *Client) Self(ctx context.Context) (Info, error) {
	var out Info
	err := c.do(ctx, http.MethodGet, "/v1/servers/self", nil, &out, true)
	return out, err
}

// Rotate replaces the secret; the old one stops working at once.
func (c *Client) Rotate(ctx context.Context) (Credentials, error) {
	var out Credentials
	err := c.do(ctx, http.MethodPost, "/v1/servers/self/rotate", nil, &out, true)
	if err == nil {
		c.Secret = out.Secret
	}
	return out, err
}

// Delete removes the registration.
func (c *Client) Delete(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/v1/servers/self", nil, nil, true)
}

// Push sends notifications in batches of MaxBatch and returns one result per
// notification, in order. A batch that fails as a whole gets results that
// say what to do (rejected, retry or rate_limited); the first such error is
// returned as well. After a 401, 403 or 429 the remaining batches are not
// sent and get the same result.
func (c *Client) Push(ctx context.Context, ns []Notification) ([]Result, Quota, error) {
	results := make([]Result, 0, len(ns))
	var quota Quota
	var firstErr error
	var stop *Result
	for start := 0; start < len(ns); start += MaxBatch {
		batch := ns[start:min(start+MaxBatch, len(ns))]
		if stop != nil {
			results = appendN(results, *stop, len(batch))
			continue
		}
		var out struct {
			Results []json.RawMessage `json:"results"`
			Quota   Quota             `json:"quota"`
		}
		err := c.do(ctx, http.MethodPost, "/v1/push", map[string]any{"notifications": batch}, &out, true)
		if err == nil && len(out.Results) != len(batch) {
			err = fmt.Errorf("relay: %d results for %d notifications", len(out.Results), len(batch))
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			r := batchResult(err)
			results = appendN(results, r, len(batch))
			var re *Error
			if errors.As(err, &re) && (re.StatusCode == 401 || re.StatusCode == 403 || re.StatusCode == 429) {
				stop = &r
			}
			continue
		}
		quota = out.Quota
		for _, raw := range out.Results {
			results = append(results, parseResult(raw))
		}
	}
	return results, quota, firstErr
}

func appendN(rs []Result, r Result, n int) []Result {
	for range n {
		rs = append(rs, r)
	}
	return rs
}

func parseResult(raw json.RawMessage) Result {
	var r struct {
		Status     Status  `json:"status"`
		Reason     string  `json:"reason"`
		RetryAfter float64 `json:"retry_after"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return Result{Status: Retry, Reason: "unreadable_result"}
	}
	switch r.Status {
	case Sent, Gone, Retry, Rejected, RateLimited:
	default:
		r.Status = Retry // the spec: an unknown status is retry
	}
	return Result{Status: r.Status, Reason: r.Reason, RetryAfter: time.Duration(r.RetryAfter * float64(time.Second))}
}

// batchResult turns a whole-request error into a per-notification result.
func batchResult(err error) Result {
	var re *Error
	if !errors.As(err, &re) {
		return Result{Status: Retry, Reason: "network"}
	}
	switch {
	case re.StatusCode == 429:
		return Result{Status: RateLimited, Reason: orDefault(re.Code, "rate_limited"), RetryAfter: re.RetryAfter}
	case re.StatusCode >= 500:
		return Result{Status: Retry, Reason: orDefault(re.Code, "relay_error"), RetryAfter: re.RetryAfter}
	default:
		return Result{Status: Rejected, Reason: orDefault(re.Code, "http_"+strconv.Itoa(re.StatusCode))}
	}
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (c *Client) do(ctx context.Context, method, path string, in, out any, auth bool) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base()+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("content-type", "application/json")
	}
	req.Header.Set("accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("user-agent", c.UserAgent)
	}
	if auth {
		if c.ServerID == "" || c.Secret == "" {
			return errors.New("relay: no server credentials")
		}
		req.Header.Set("authorization", "Bearer "+c.ServerID+"."+c.Secret)
	}
	res, err := httpClient(c.HTTP).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("relay: %s %s: unreachable", method, path)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		e := &Error{StatusCode: res.StatusCode, RetryAfter: retryAfter(res.Header.Get("retry-after"))}
		var eb struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &eb) == nil {
			e.Code, e.Message = eb.Error, eb.Message
		}
		return e
	}
	if out == nil || res.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("relay: unreadable response to %s %s", method, path)
	}
	return nil
}

func retryAfter(h string) time.Duration {
	if h == "" {
		return 0
	}
	if s, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && s >= 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(h); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// CollapseID makes an opaque apns-collapse-id from a readable one such as
// "episode-42" (the relay and Apple see collapse ids; SPEC section 2).
// key is a per-server secret; the result is 32 hex characters.
func CollapseID(key []byte, readable string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(readable))
	return hex.EncodeToString(m.Sum(nil)[:16])
}

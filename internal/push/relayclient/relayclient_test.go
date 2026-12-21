// SPDX-License-Identifier: AGPL-3.0-or-later
// Shared with the push relay; keep in step with its specification.

package relayclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/push/pushcrypto"
)

const secretToken = "deadbeefcafe0000deadbeefcafe0000deadbeefcafe0000deadbeefcafe0000"

func TestRegisterAndSelf(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/servers":
			var in map[string]string
			json.NewDecoder(r.Body).Decode(&in)
			if in["name"] != "Test" || r.Header.Get("authorization") != "" {
				w.WriteHeader(400)
				return
			}
			w.WriteHeader(201)
			fmt.Fprint(w, `{"server_id":"srv_1","secret":"s3cret","quota_per_day":5000}`)
		case "GET /v1/servers/self":
			if r.Header.Get("authorization") != "Bearer srv_1.s3cret" {
				w.WriteHeader(401)
				fmt.Fprint(w, `{"error":"unauthorized","message":"no"}`)
				return
			}
			fmt.Fprint(w, `{"server_id":"srv_1","status":"active","quota_per_day":5000,"used_today":3,"created_at":1766000000}`)
		case "POST /v1/servers/self/rotate":
			fmt.Fprint(w, `{"server_id":"srv_1","secret":"n3w"}`)
		case "DELETE /v1/servers/self":
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	cr, err := Register(ctx, srv.URL, "Test", "", nil)
	if err != nil || cr.ServerID != "srv_1" || cr.Secret != "s3cret" || cr.QuotaPerDay != 5000 {
		t.Fatalf("%+v %v", cr, err)
	}
	c := &Client{BaseURL: srv.URL + "/", ServerID: cr.ServerID, Secret: cr.Secret}
	info, err := c.Self(ctx)
	if err != nil || info.UsedToday != 3 || info.Status != "active" {
		t.Fatalf("%+v %v", info, err)
	}
	if _, err := c.Rotate(ctx); err != nil || c.Secret != "n3w" {
		t.Fatalf("rotate: %v %q", err, c.Secret)
	}
	// The new secret is now wrong for this fake: expect a typed 401.
	_, err = c.Self(ctx)
	var re *Error
	if !errors.As(err, &re) || re.StatusCode != 401 || re.Code != "unauthorized" {
		t.Fatalf("want 401, got %v", err)
	}
	if err := c.Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Client{BaseURL: srv.URL}).Self(ctx); err == nil {
		t.Fatal("no credentials accepted")
	}
}

func TestPushBatchingAndStatuses(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var in struct {
			Notifications []Notification `json:"notifications"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Notifications) > MaxBatch {
			w.WriteHeader(400)
			return
		}
		res := []map[string]any{}
		for _, n := range in.Notifications {
			switch {
			case strings.HasPrefix(n.Token, "dead"):
				res = append(res, map[string]any{"status": "gone", "reason": "Unregistered"})
			case strings.HasPrefix(n.Token, "busy"):
				res = append(res, map[string]any{"status": "retry", "reason": "TooManyRequests", "retry_after": 60})
			case strings.HasPrefix(n.Token, "weird"):
				res = append(res, map[string]any{"status": "something_new"})
			default:
				if n.PushType == Alert && n.Envelope == nil {
					res = append(res, map[string]any{"status": "rejected", "reason": "bad_envelope"})
					continue
				}
				res = append(res, map[string]any{"status": "sent"})
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"results": res, "quota": map[string]int{"used_today": 250, "quota_per_day": 5000}})
	}))
	defer srv.Close()

	priv, _ := pushcrypto.GenerateKey()
	env, _ := pushcrypto.Seal(priv.PublicKey().Bytes(), []byte("{}"))
	var ns []Notification
	for i := range 250 {
		ns = append(ns, Notification{Token: fmt.Sprintf("%064x", i+1), Environment: Production, PushType: Alert, Envelope: &env})
	}
	ns[3].Token = "dead" + ns[3].Token[4:]
	ns[150].Token = "busy" + ns[150].Token[4:]
	ns[249].Token = "weird"
	ns[10].Envelope = nil

	c := &Client{BaseURL: srv.URL, ServerID: "srv_1", Secret: "x"}
	rs, q, err := c.Push(context.Background(), ns)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 || len(rs) != 250 || q.UsedToday != 250 {
		t.Fatalf("calls=%d results=%d quota=%+v", calls.Load(), len(rs), q)
	}
	if rs[3].Status != Gone || rs[3].Reason != "Unregistered" {
		t.Errorf("gone: %+v", rs[3])
	}
	if rs[150].Status != Retry || rs[150].RetryAfter != time.Minute {
		t.Errorf("retry: %+v", rs[150])
	}
	if rs[249].Status != Retry {
		t.Errorf("unknown status must be retry: %+v", rs[249])
	}
	if rs[10].Status != Rejected {
		t.Errorf("rejected: %+v", rs[10])
	}
	if rs[0].Status != Sent || rs[200].Status != Sent {
		t.Errorf("sent: %+v %+v", rs[0], rs[200])
	}
}

func TestPushWholeRequestErrors(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("retry-after", "3600")
		w.WriteHeader(429)
		fmt.Fprint(w, `{"error":"rate_limited","message":"daily quota spent"}`)
	}))
	defer srv.Close()
	ns := make([]Notification, 150)
	for i := range ns {
		ns[i] = Notification{Token: secretToken, Environment: Production, PushType: Background}
	}
	c := &Client{BaseURL: srv.URL, ServerID: "srv_1", Secret: "x"}
	rs, _, err := c.Push(context.Background(), ns)
	var re *Error
	if !errors.As(err, &re) || re.StatusCode != 429 || re.RetryAfter != time.Hour {
		t.Fatalf("err = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("kept sending after 429: %d calls", calls.Load())
	}
	if len(rs) != 150 || rs[0].Status != RateLimited || rs[149].Status != RateLimited || rs[149].RetryAfter != time.Hour {
		t.Fatalf("results: %d %+v %+v", len(rs), rs[0], rs[149])
	}
	if strings.Contains(err.Error(), secretToken) {
		t.Fatal("token in error")
	}
}

func TestPushServerErrorAndNetwork(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }))
	c := &Client{BaseURL: srv.URL, ServerID: "srv_1", Secret: "x"}
	ns := []Notification{{Token: secretToken, Environment: Sandbox, PushType: Background}}
	rs, _, err := c.Push(context.Background(), ns)
	if err == nil || rs[0].Status != Retry {
		t.Fatalf("%+v %v", rs, err)
	}
	srv.Close()
	rs, _, err = c.Push(context.Background(), ns)
	if err == nil || rs[0].Status != Retry || rs[0].Reason != "network" || strings.Contains(err.Error(), secretToken) {
		t.Fatalf("%+v %v", rs, err)
	}
	// Mismatched result count is an error, not a panic.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"results":[],"quota":{}}`)
	}))
	defer srv2.Close()
	c.BaseURL = srv2.URL
	if rs, _, err := c.Push(context.Background(), ns); err == nil || rs[0].Status != Retry {
		t.Fatalf("%+v %v", rs, err)
	}
}

func TestBlockedStopsBatches(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(403)
		fmt.Fprint(w, `{"error":"blocked","message":"blocked by the relay admin"}`)
	}))
	defer srv.Close()
	ns := make([]Notification, 201)
	c := &Client{BaseURL: srv.URL, ServerID: "srv_1", Secret: "x"}
	rs, _, err := c.Push(context.Background(), ns)
	if err == nil || calls.Load() != 1 || len(rs) != 201 || rs[200].Status != Rejected || rs[200].Reason != "blocked" {
		t.Fatalf("calls=%d %+v %v", calls.Load(), rs[200], err)
	}
}

func TestRetryAfterDate(t *testing.T) {
	d := retryAfter(time.Now().Add(2 * time.Minute).UTC().Format(http.TimeFormat))
	if d < time.Minute || d > 2*time.Minute {
		t.Fatal(d)
	}
	if retryAfter("nonsense") != 0 || retryAfter("") != 0 {
		t.Fatal("bad header parsed")
	}
}

func TestCollapseID(t *testing.T) {
	a := CollapseID([]byte("k"), "episode-42")
	if len(a) != 32 || a == CollapseID([]byte("k"), "episode-43") || a != CollapseID([]byte("k"), "episode-42") {
		t.Fatal(a)
	}
}

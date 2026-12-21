// SPDX-License-Identifier: AGPL-3.0-or-later

package push

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/push/pushcrypto"
	"phon/internal/push/relayclient"
	"phon/internal/store"
)

// fakeRelay answers /v1/push with the statuses handed to it, records what it
// got, and answers 401 while unauthorized is set.
type fakeRelay struct {
	mu           sync.Mutex
	got          [][]relayclient.Notification
	auths        []string
	statuses     []string // consumed one per notification; empty = sent
	unauthorized bool
	registered   int
}

func (f *fakeRelay) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/v1/servers":
		f.registered++
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]any{"server_id": "srv_new", "secret": "s2", "quota_per_day": 5000})
		return
	case "/v1/push":
	default:
		http.NotFound(w, r)
		return
	}
	f.auths = append(f.auths, r.Header.Get("Authorization"))
	if f.unauthorized && r.Header.Get("Authorization") == "Bearer srv_old.s1" {
		w.WriteHeader(401)
		w.Write([]byte(`{"error":"unauthorized"}`))
		return
	}
	var in struct {
		Notifications []relayclient.Notification `json:"notifications"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	f.got = append(f.got, in.Notifications)
	var res []map[string]any
	for range in.Notifications {
		st := "sent"
		if len(f.statuses) > 0 {
			st, f.statuses = f.statuses[0], f.statuses[1:]
		}
		m := map[string]any{"status": st}
		if st == "retry" {
			m["retry_after"] = 0.05
		}
		res = append(res, m)
	}
	json.NewEncoder(w).Encode(map[string]any{"results": res, "quota": map[string]int{"used_today": 1, "quota_per_day": 5000}})
}

func (f *fakeRelay) last() []relayclient.Notification {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.got) == 0 {
		return nil
	}
	return f.got[len(f.got)-1]
}

func (f *fakeRelay) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.got)
}

func relayEnv(t *testing.T) (*store.Store, *fakeRelay, *Relay, int64) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fakeRelay{}
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)
	r, err := NewRelay(st, nil, "https://phon.example.org", relayclient.Client{BaseURL: srv.URL, ServerID: "srv_old", Secret: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	r.Register = func(ctx context.Context) (relayclient.Credentials, error) {
		return relayclient.Register(ctx, srv.URL, "test", "", nil)
	}
	user, _ := st.CreateUser("u", false)
	return st, f, r, user
}

func addDevice(t *testing.T, st *store.Store, user int64, tok, platform string) *ecdh.PrivateKey {
	t.Helper()
	priv, _ := pushcrypto.GenerateKey()
	if err := st.PutAPNsDevice(user, tok, "production", "fm.phon.app", "x", platform, priv.PublicKey().Bytes()); err != nil {
		t.Fatal(err)
	}
	return priv
}

func TestRelayAlerts(t *testing.T) {
	st, f, r, user := relayEnv(t)
	priv := addDevice(t, st, user, strings.Repeat("ab", 32), "ipados")
	st.PutAPNsDevice(user, strings.Repeat("cd", 32), "production", "", "old build", "ios", nil) // no push key
	n := &Notifier{Store: st, Relay: r, SilentEvery: time.Hour}

	msg := Message{Title: "The Daily", Body: "Tuesday", URL: "/episode/42", Tag: "episode-42", EpisodeID: 42, Thread: "show-7", Image: "/api/art/episode/42?s=384"}
	if got := n.Send(context.Background(), user, msg); got != 1 {
		t.Fatalf("delivered %d", got)
	}
	ns := f.last()
	if len(ns) != 1 {
		t.Fatalf("alert went to %d devices; the one without a key must be skipped", len(ns))
	}
	a := ns[0]
	if a.PushType != "alert" || a.Envelope == nil || a.CollapseID == "" || strings.Contains(a.CollapseID, "episode") {
		t.Fatalf("notification %+v", a)
	}
	p, err := pushcrypto.OpenPayload(priv, *a.Envelope)
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != pushcrypto.KindEpisode || p.Server != "https://phon.example.org" || p.Title != "The Daily" || p.EpisodeID != 42 ||
		p.Thread != "show-7" || p.URL != "/episode/42" || p.Image != msg.Image || time.Since(time.Unix(p.SentAt, 0)) > time.Minute {
		t.Fatalf("payload %+v", p)
	}

	// The test push says so.
	n.Send(context.Background(), user, Message{Title: "Phon", Body: "Notifications are on", Tag: "test", Kind: "test"})
	if p, _ := pushcrypto.OpenPayload(priv, *f.last()[0].Envelope); p.Kind != pushcrypto.KindTest {
		t.Fatalf("test kind %q", p.Kind)
	}

	// A silent sync goes to every device, without an envelope.
	n.Changed(user)
	time.Sleep(100 * time.Millisecond)
	ns = f.last()
	if len(ns) != 2 || ns[0].PushType != "background" || ns[0].Envelope != nil || ns[1].Envelope != nil {
		t.Fatalf("silent %+v", ns)
	}

	// Edge offers are sealed for devices with a key, bare for the rest.
	n.EdgeOffer(user, 77)
	time.Sleep(100 * time.Millisecond)
	ns = f.last()
	if len(ns) != 2 || ns[0].Envelope == nil || ns[1].Envelope != nil {
		t.Fatalf("edge offer %+v", ns)
	}
	if p, _ := pushcrypto.OpenPayload(priv, *ns[0].Envelope); p.Kind != pushcrypto.KindEdgeJob || p.Job != "77" {
		t.Fatalf("edge payload %+v", p)
	}
}

func TestRelayResults(t *testing.T) {
	st, f, r, user := relayEnv(t)
	addDevice(t, st, user, strings.Repeat("ab", 32), "ios")
	addDevice(t, st, user, strings.Repeat("cd", 32), "ios")
	n := &Notifier{Store: st, Relay: r}
	msg := Message{Title: "t", Tag: "inbox"}

	// gone deletes the device; retry comes back on its own.
	f.statuses = []string{"gone", "retry", "sent"}
	n.Send(context.Background(), user, msg)
	if devs, _ := st.APNsDevices(user); len(devs) != 1 {
		t.Fatalf("gone device kept: %d", len(devs))
	}
	deadline := time.Now().Add(2 * time.Second)
	for f.calls() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if f.calls() != 2 || len(f.last()) != 1 {
		t.Fatalf("retry not resent: %d calls", f.calls())
	}

	// A 401 re-registers and sends once more with the new credentials.
	f.mu.Lock()
	f.unauthorized = true
	f.mu.Unlock()
	if got := n.Send(context.Background(), user, msg); got != 1 {
		t.Fatalf("after 401 delivered %d", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.registered != 1 || f.auths[len(f.auths)-1] != "Bearer srv_new.s2" || r.client.ServerID != "srv_new" {
		t.Fatalf("re-register: %d, auths %v", f.registered, f.auths)
	}
}

// The relay's opening vectors (testdata/v1.json) open with
// the copied pushcrypto exactly as specified.
func TestRelayVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Vectors []struct {
			Name      string              `json:"name"`
			Valid     bool                `json:"valid"`
			SK        string              `json:"sk"`
			Envelope  pushcrypto.Envelope `json:"envelope"`
			Plaintext json.RawMessage     `json:"plaintext"`
		} `json:"vectors"`
	}
	if err := json.Unmarshal(raw, &file); err != nil || len(file.Vectors) == 0 {
		t.Fatalf("vectors: %v", err)
	}
	for _, v := range file.Vectors {
		sk, _ := base64.StdEncoding.DecodeString(v.SK)
		priv, err := ecdh.X25519().NewPrivateKey(sk)
		if err != nil {
			t.Fatal(v.Name, err)
		}
		pt, err := pushcrypto.Open(priv, v.Envelope)
		if !v.Valid {
			if err == nil {
				t.Errorf("%s: opened an invalid vector", v.Name)
			}
			continue
		}
		var want string
		if json.Unmarshal(v.Plaintext, &want) != nil {
			want = string(v.Plaintext)
		}
		if err != nil || string(pt) != want {
			t.Errorf("%s: %v %q", v.Name, err, pt)
		}
	}
}

// Concurrent 401s register once, and a failed registration is not retried
// on every delivery.
func TestRelayReregisterOnce(t *testing.T) {
	var calls atomic.Int32
	r := &Relay{}
	r.client.ServerID = "srv_old"
	r.Register = func(ctx context.Context) (relayclient.Credentials, error) {
		calls.Add(1)
		time.Sleep(50 * time.Millisecond)
		return relayclient.Credentials{ServerID: "srv_new", Secret: "s"}, nil
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); r.reregister("srv_old") }()
	}
	wg.Wait()
	if calls.Load() != 1 || r.ServerID() != "srv_new" {
		t.Fatalf("%d registrations, server %s", calls.Load(), r.ServerID())
	}
	r.Register = func(ctx context.Context) (relayclient.Credentials, error) {
		calls.Add(1)
		return relayclient.Credentials{}, errors.New("refused")
	}
	r.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	r.regAt = time.Time{}
	r.reregister("srv_new")
	r.reregister("srv_new")
	if calls.Load() != 2 {
		t.Fatalf("failed registration retried at once: %d", calls.Load())
	}
}

// Each device is sent with its own app's bundle id as the topic; an unknown
// or empty bundle id goes without one (the relay's default app).
func TestRelayTopic(t *testing.T) {
	st, f, r, user := relayEnv(t)
	st.PutAPNsDevice(user, strings.Repeat("ab", 32), "production", "com.example.old", "old app", "ios", nil)
	addDevice(t, st, user, strings.Repeat("cd", 32), "ios") // fm.phon.app
	st.PutAPNsDevice(user, strings.Repeat("ef", 32), "production", "com.example.fork", "fork", "ios", nil)
	st.PutAPNsDevice(user, strings.Repeat("12", 32), "production", "", "old build", "ios", nil)
	n := &Notifier{Store: st, Relay: r, SilentEvery: time.Hour}
	n.Changed(user)
	time.Sleep(100 * time.Millisecond)
	got := map[string]string{}
	for _, x := range f.last() {
		got[x.Token[:2]] = x.Topic
	}
	want := map[string]string{"ab": "", "cd": "fm.phon.app", "ef": "", "12": ""}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("topics %v, want %v", got, want)
		}
	}
}

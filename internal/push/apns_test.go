// SPDX-License-Identifier: AGPL-3.0-or-later

package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/store"
)

func testAPNs(t *testing.T, h http.HandlerFunc) (*APNs, *ecdsa.PrivateKey) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	p8 := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	a, err := NewAPNs(p8, "KEY123", "76L847LW9X", "fm.phon.app", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	a.Hosts = map[string]string{"sandbox": srv.URL, "production": srv.URL}
	return a, key
}

func verifyJWT(t *testing.T, tok string, pub *ecdsa.PublicKey) {
	t.Helper()
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt: %q", tok)
	}
	var hdr map[string]string
	b, _ := b64.DecodeString(parts[0])
	json.Unmarshal(b, &hdr)
	var claims map[string]any
	b, _ = b64.DecodeString(parts[1])
	json.Unmarshal(b, &claims)
	if hdr["alg"] != "ES256" || hdr["kid"] != "KEY123" || claims["iss"] != "76L847LW9X" || claims["iat"] == nil {
		t.Fatalf("jwt header %v claims %v", hdr, claims)
	}
	sig, _ := b64.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("jwt signature does not verify")
	}
}

func TestAPNsSend(t *testing.T) {
	var got *http.Request
	var body []byte
	var mu sync.Mutex
	status, reason := 200, ""
	a, key := testAPNs(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		got, body = r, nil
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
		if reason != "" {
			io.WriteString(w, `{"reason":"`+reason+`"}`)
		}
	})
	tok := strings.Repeat("ab", 32)
	msg := Compose([]store.Episode{{ID: 42, ShowID: 7, ShowTitle: "S", Title: "Ep"}})
	badge := 3
	msg.Badge = &badge
	res, err := a.Send(context.Background(), "sandbox", tok, APNsRequest{Payload: AlertPayload(msg), CollapseID: msg.Tag})
	if err != nil || !res.OK {
		t.Fatalf("send: %+v %v", res, err)
	}
	if got.URL.Path != "/3/device/"+tok || got.Header.Get("apns-topic") != "fm.phon.app" || got.Header.Get("apns-push-type") != "alert" ||
		got.Header.Get("apns-priority") != "10" || got.Header.Get("apns-collapse-id") != "episode-42" {
		t.Fatalf("request: %s %v", got.URL.Path, got.Header)
	}
	verifyJWT(t, strings.TrimPrefix(got.Header.Get("authorization"), "bearer "), &key.PublicKey)
	var p struct {
		Aps struct {
			Alert   map[string]string `json:"alert"`
			Badge   int               `json:"badge"`
			Thread  string            `json:"thread-id"`
			Mutable int               `json:"mutable-content"`
		} `json:"aps"`
		EpisodeID int64  `json:"episode_id"`
		Image     string `json:"image_url"`
	}
	json.Unmarshal(body, &p)
	if p.Aps.Alert["title"] != "S" || p.Aps.Badge != 3 || p.Aps.Thread != "show-7" || p.Aps.Mutable != 1 || p.EpisodeID != 42 || !strings.HasPrefix(p.Image, "/api/art/episode/42") {
		t.Fatalf("payload: %s", body)
	}
	// silent push
	if _, err := a.Send(context.Background(), "production", tok, APNsRequest{Payload: SilentPayload, Background: true}); err != nil {
		t.Fatal(err)
	}
	if got.Header.Get("apns-push-type") != "background" || got.Header.Get("apns-priority") != "5" || !strings.Contains(string(body), `"content-available":1`) {
		t.Fatalf("silent: %v %s", got.Header, body)
	}
	// tokens APNs no longer accepts are gone; other errors are not, and never quote the token
	for _, c := range []struct {
		status int
		reason string
		gone   bool
	}{{410, "Unregistered", true}, {400, "BadDeviceToken", true}, {400, "DeviceTokenNotForTopic", true}, {429, "TooManyRequests", false}, {500, "InternalServerError", false}} {
		mu.Lock()
		status, reason = c.status, c.reason
		mu.Unlock()
		res, err := a.Send(context.Background(), "sandbox", tok, APNsRequest{Payload: SilentPayload})
		if err == nil || res.Gone != c.gone || strings.Contains(err.Error(), tok) {
			t.Fatalf("%d %s: %+v %v", c.status, c.reason, res, err)
		}
	}
	if _, err := a.Send(context.Background(), "nowhere", tok, APNsRequest{}); err == nil {
		t.Fatal("unknown environment accepted")
	}
}

func TestAPNsTokenReuse(t *testing.T) {
	a, _ := testAPNs(t, func(w http.ResponseWriter, r *http.Request) {})
	now := time.Unix(1_800_000_000, 0)
	a.Now = func() time.Time { return now }
	t1, _ := a.token()
	now = now.Add(30 * time.Minute)
	if t2, _ := a.token(); t2 != t1 {
		t.Fatal("token not reused within 40 minutes")
	}
	now = now.Add(15 * time.Minute)
	if t3, _ := a.token(); t3 == t1 {
		t.Fatal("token not refreshed after 40 minutes")
	}
}

func TestNotifierAPNs(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	user, _ := st.CreateUser("u", false)
	tok := strings.Repeat("cd", 32)
	st.PutAPNsDevice(user, tok, "sandbox", "fm.phon.app", "iPhone", "ios", nil)
	var alerts, silent atomic.Int32
	a, _ := testAPNs(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("apns-push-type") == "background" {
			silent.Add(1)
		} else {
			alerts.Add(1)
		}
	})
	n := &Notifier{Store: st, APNs: a, SilentEvery: 300 * time.Millisecond}
	if got := n.Send(context.Background(), user, Message{Title: "Phon", Body: "test", Tag: "test"}); got != 1 || alerts.Load() != 1 {
		t.Fatalf("delivered %d, alerts %d", got, alerts.Load())
	}
	// silent pushes: the first goes at once, a burst during the window becomes one more at its end
	n.Changed(user)
	time.Sleep(50 * time.Millisecond)
	for i := 0; i < 5; i++ {
		n.Changed(user)
	}
	time.Sleep(100 * time.Millisecond)
	if silent.Load() != 1 {
		t.Fatalf("silent after the first change: %d", silent.Load())
	}
	time.Sleep(400 * time.Millisecond)
	if silent.Load() != 2 {
		t.Fatalf("silent after the window: %d, want 2", silent.Load())
	}
}

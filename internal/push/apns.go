// SPDX-License-Identifier: AGPL-3.0-or-later

package push

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// APNs sends notifications to the native app through Apple's push service,
// token-based (a .p8 signing key): native app requests 3. Device
// tokens are capabilities, so they never appear in errors or logs.
type APNs struct {
	KeyID, TeamID, Topic string
	Client               *http.Client
	Now                  func() time.Time
	// Hosts maps "sandbox" and "production" to the APNs base URL (tests override it).
	Hosts map[string]string

	key   *ecdsa.PrivateKey
	mu    sync.Mutex
	jwt   string
	jwtAt time.Time
}

// APNs hosts by device environment: development builds use the sandbox.
var APNsHosts = map[string]string{
	"sandbox":    "https://api.sandbox.push.apple.com",
	"production": "https://api.push.apple.com",
}

// NewAPNs parses the .p8 key (PEM, PKCS#8 EC P-256) and returns a sender.
func NewAPNs(keyPEM []byte, keyID, teamID, topic string, client *http.Client) (*APNs, error) {
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, errors.New("apns: the key is not PEM (expected the .p8 file's contents)")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("apns: the key is not a PKCS#8 private key")
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("apns: the key is not an EC key")
	}
	if keyID == "" || teamID == "" || topic == "" {
		return nil, errors.New("apns: key ID, team ID and topic are required")
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	return &APNs{KeyID: keyID, TeamID: teamID, Topic: topic, Client: client, Now: time.Now, Hosts: APNsHosts, key: ec}, nil
}

// token returns the provider JWT, reused for 40 minutes (Apple wants a new
// one at most every 20 and at least every 60 minutes).
func (a *APNs) token() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.Now()
	if a.jwt != "" && now.Sub(a.jwtAt) < 40*time.Minute {
		return a.jwt, nil
	}
	header, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": a.KeyID})
	claims, _ := json.Marshal(map[string]any{"iss": a.TeamID, "iat": now.Unix()})
	unsigned := b64.EncodeToString(header) + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, a.key, sum[:])
	if err != nil {
		return "", err
	}
	raw := make([]byte, 64)
	r.FillBytes(raw[:32])
	s.FillBytes(raw[32:])
	a.jwt, a.jwtAt = unsigned+"."+b64.EncodeToString(raw), now
	return a.jwt, nil
}

// APNsRequest is one notification.
type APNsRequest struct {
	Payload    []byte // the JSON with "aps"
	Background bool   // content-available only: push type background, priority 5
	CollapseID string // same id replaces the notification on screen
	Expiration time.Time
}

// Send delivers one notification to a device token in an environment.
func (a *APNs) Send(ctx context.Context, environment, deviceToken string, req APNsRequest) (Result, error) {
	host := a.Hosts[environment]
	if host == "" {
		return Result{Gone: true}, errors.New("apns: unknown environment")
	}
	jwt, err := a.token()
	if err != nil {
		return Result{}, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, host+"/3/device/"+deviceToken, bytes.NewReader(req.Payload))
	if err != nil {
		return Result{Gone: true}, errors.New("apns: bad device token")
	}
	hr.Header.Set("authorization", "bearer "+jwt)
	hr.Header.Set("apns-topic", a.Topic)
	hr.Header.Set("content-type", "application/json")
	if req.Background {
		hr.Header.Set("apns-push-type", "background")
		hr.Header.Set("apns-priority", "5")
	} else {
		hr.Header.Set("apns-push-type", "alert")
		hr.Header.Set("apns-priority", "10")
	}
	if req.CollapseID != "" {
		hr.Header.Set("apns-collapse-id", req.CollapseID)
	}
	if !req.Expiration.IsZero() {
		hr.Header.Set("apns-expiration", strconv.FormatInt(req.Expiration.Unix(), 10))
	}
	res, err := a.Client.Do(hr)
	if err != nil {
		return Result{}, fmt.Errorf("apns: %s", errKind(err))
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK {
		return Result{OK: true, Code: 200}, nil
	}
	var body struct {
		Reason string `json:"reason"`
	}
	json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&body)
	gone := res.StatusCode == http.StatusGone ||
		body.Reason == "BadDeviceToken" || body.Reason == "Unregistered" || body.Reason == "DeviceTokenNotForTopic"
	return Result{Code: res.StatusCode, Gone: gone}, fmt.Errorf("apns: %d %s", res.StatusCode, body.Reason)
}

// errKind describes a network error without its URL (which holds the token).
func errKind(err error) string {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) {
		if inner := ue.Unwrap(); inner != nil {
			err = inner
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	return err.Error()
}

// AlertPayload builds the "aps" JSON for a new-episode message.
func AlertPayload(msg Message) []byte {
	aps := map[string]any{
		"alert":           map[string]string{"title": msg.Title, "body": msg.Body},
		"sound":           "default",
		"mutable-content": 1,
	}
	if msg.Thread != "" {
		aps["thread-id"] = msg.Thread
	}
	if msg.Badge != nil {
		aps["badge"] = *msg.Badge
	} else {
		aps["badge"] = 0 // no unread count on the app icon; 0 clears one
	}
	p := map[string]any{"aps": aps, "url": msg.URL}
	if msg.EpisodeID != 0 {
		p["episode_id"] = msg.EpisodeID
	}
	if msg.Image != "" {
		p["image_url"] = msg.Image
	}
	b, _ := json.Marshal(p)
	return b
}

// SilentPayload is the background "something changed, sync" notification.
var SilentPayload = []byte(`{"aps":{"content-available":1}}`)

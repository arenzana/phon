// SPDX-License-Identifier: AGPL-3.0-or-later

// Package push sends Web Push notifications (RFC 8030) with VAPID (RFC 8292)
// and aes128gcm message encryption (RFC 8291), using only the standard library.
package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

var b64 = base64.RawURLEncoding

// Keys is a VAPID key pair in the form browsers and password managers hold it:
// base64url, the public key as an uncompressed P-256 point (65 bytes), the
// private key as the 32-byte scalar.
type Keys struct {
	Public, Private string
}

// GenerateKeys makes a new VAPID key pair.
func GenerateKeys() (Keys, error) {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return Keys{}, err
	}
	return Keys{Public: b64.EncodeToString(k.PublicKey().Bytes()), Private: b64.EncodeToString(k.Bytes())}, nil
}

// Sender delivers messages to push services.
type Sender struct {
	Client  *http.Client
	Subject string // who runs this server: an https URL or mailto:, sent to push services
	public  string
	signer  *ecdsa.PrivateKey
	Now     func() time.Time
}

// NewSender checks the keys and returns a sender.
func NewSender(keys Keys, subject string, client *http.Client) (*Sender, error) {
	priv, err := b64.DecodeString(keys.Private)
	if err != nil || len(priv) != 32 {
		return nil, errors.New("push: the VAPID private key must be 32 bytes, base64url")
	}
	k, err := ecdh.P256().NewPrivateKey(priv)
	if err != nil {
		return nil, errors.New("push: the VAPID private key is not valid")
	}
	if pub := b64.EncodeToString(k.PublicKey().Bytes()); keys.Public != "" && keys.Public != pub {
		return nil, errors.New("push: the VAPID public key does not match the private key")
	}
	pt := k.PublicKey().Bytes()
	signer, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), priv)
	if err != nil {
		return nil, errors.New("push: the VAPID private key is not valid")
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	return &Sender{Client: client, Subject: subject, public: b64.EncodeToString(pt), signer: signer, Now: time.Now}, nil
}

// PublicKey is what browsers pass as applicationServerKey.
func (s *Sender) PublicKey() string { return s.public }

// Result of a delivery attempt.
type Result struct {
	OK   bool
	Gone bool // the subscription no longer exists: forget it
	Code int
}

var errTooLarge = errors.New("push: payload too large")

// Options for one message.
type Options struct {
	TTL     time.Duration // how long the push service keeps it for an offline device; 0 = 1 day
	Urgency string        // very-low | low | normal | high; "" = normal
	Topic   string        // a newer message with the same topic replaces an undelivered one
}

// Send encrypts payload for one subscription and posts it. The endpoint is a
// capability URL and never appears in the returned error.
func (s *Sender) Send(ctx context.Context, endpoint, p256dh, auth string, payload []byte, o Options) (Result, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" {
		return Result{Gone: true}, errors.New("push: bad endpoint")
	}
	body, err := encrypt(payload, p256dh, auth, nil, nil)
	if errors.Is(err, errTooLarge) {
		return Result{}, err // this message, not the subscription, is at fault
	}
	if err != nil {
		return Result{Gone: true}, err
	}
	token, err := s.vapid(u.Scheme + "://" + u.Host)
	if err != nil {
		return Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Result{Gone: true}, errors.New("push: bad endpoint")
	}
	ttl := o.TTL
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", strconv.Itoa(int(ttl.Seconds())))
	req.Header.Set("Authorization", "vapid t="+token+", k="+s.public)
	if o.Urgency != "" {
		req.Header.Set("Urgency", o.Urgency)
	}
	if o.Topic != "" {
		req.Header.Set("Topic", o.Topic)
	}
	res, err := s.Client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("push: delivery to %s failed", u.Host)
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	r := Result{Code: res.StatusCode, OK: res.StatusCode/100 == 2, Gone: res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone}
	if !r.OK {
		return r, fmt.Errorf("push: %s answered %d", u.Host, res.StatusCode)
	}
	return r, nil
}

// vapid returns a signed JWT for one push service origin, valid for 12 hours.
func (s *Sender) vapid(audience string) (string, error) {
	header := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": audience, "exp": s.Now().Add(12 * time.Hour).Unix(), "sub": s.Subject})
	unsigned := header + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	r, sig, err := ecdsa.Sign(rand.Reader, s.signer, sum[:])
	if err != nil {
		return "", err
	}
	raw := make([]byte, 64)
	r.FillBytes(raw[:32])
	sig.FillBytes(raw[32:])
	return unsigned + "." + b64.EncodeToString(raw), nil
}

// MaxPayload is the largest plaintext that fits one 4096-byte record.
const MaxPayload = 3993

// encrypt builds an aes128gcm body (RFC 8188 with the RFC 8291 key
// derivation). salt and ephemeral are random unless given (tests).
func encrypt(plaintext []byte, p256dh, auth string, salt []byte, ephemeral *ecdh.PrivateKey) ([]byte, error) {
	if len(plaintext) > MaxPayload {
		return nil, errTooLarge
	}
	uaBytes, err := b64.DecodeString(trimPad(p256dh))
	if err != nil {
		return nil, errors.New("push: bad subscription key")
	}
	uaPub, err := ecdh.P256().NewPublicKey(uaBytes)
	if err != nil {
		return nil, errors.New("push: bad subscription key")
	}
	authSecret, err := b64.DecodeString(trimPad(auth))
	if err != nil || len(authSecret) < 16 {
		return nil, errors.New("push: bad subscription secret")
	}
	if ephemeral == nil {
		if ephemeral, err = ecdh.P256().GenerateKey(rand.Reader); err != nil {
			return nil, err
		}
	}
	if salt == nil {
		salt = make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}
	}
	shared, err := ephemeral.ECDH(uaPub)
	if err != nil {
		return nil, err
	}
	asPub := ephemeral.PublicKey().Bytes()
	info := append(append([]byte("WebPush: info\x00"), uaBytes...), asPub...)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, string(info), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// header: salt(16) | record size(4) | key id length(1) | key id (the sender's public key)
	out := make([]byte, 0, 16+4+1+len(asPub)+len(plaintext)+1+16)
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, 4096)
	out = append(out, byte(len(asPub)))
	out = append(out, asPub...)
	record := append(append([]byte{}, plaintext...), 0x02) // 0x02 marks the last record
	return gcm.Seal(out, nonce, record, nil), nil
}

func trimPad(s string) string {
	for len(s) > 0 && s[len(s)-1] == '=' {
		s = s[:len(s)-1]
	}
	// browsers may hand over standard base64
	out := []byte(s)
	for i, c := range out {
		switch c {
		case '+':
			out[i] = '-'
		case '/':
			out[i] = '_'
		}
	}
	return string(out)
}

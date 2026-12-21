// SPDX-License-Identifier: AGPL-3.0-or-later
// Shared with the push relay; keep in step with its specification.

// Package pushcrypto is the reference implementation of the Phon push
// end-to-end encryption (docs/SPEC.md, section "Encryption"). A Phon server
// seals a notification to a device's X25519 public key; only the app's
// Notification Service Extension can open it. The relay sees the envelope
// and nothing else.
//
// Suite: HPKE (RFC 9180) base mode, DHKEM(X25519, HKDF-SHA256),
// HKDF-SHA256, ChaCha20-Poly1305. info = "wilco-push v1", aad = key id.
package pushcrypto

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"
)

// Version is the envelope version this package writes and reads.
const Version = 1

// Info is the HPKE info string (context binding) for version 1.
const Info = "wilco-push v1"

// MaxPlaintext is the largest plaintext a sender may seal, so the APNs
// payload stays well under Apple's 4096-byte limit after base64.
const MaxPlaintext = 2048

// Suite identifiers (RFC 9180 section 7), recorded for the spec and vectors.
const (
	KEMID  = 0x0020 // DHKEM(X25519, HKDF-SHA256)
	KDFID  = 0x0001 // HKDF-SHA256
	AEADID = 0x0003 // ChaCha20Poly1305
)

var (
	ErrVersion   = errors.New("pushcrypto: unsupported envelope version")
	ErrKeyID     = errors.New("pushcrypto: envelope is for another key")
	ErrTooLarge  = errors.New("pushcrypto: plaintext too large")
	ErrPublicKey = errors.New("pushcrypto: not an X25519 public key (32 bytes, standard base64)")
	ErrEnvelope  = errors.New("pushcrypto: malformed envelope")
)

// Envelope is what travels through the relay and APNs, under the "wp" key
// of the APNs payload. Byte fields are standard base64 with padding.
type Envelope struct {
	V int    `json:"v"` // 1
	K string `json:"k"` // key id of the recipient public key
	E string `json:"e"` // HPKE encapsulated key (32 bytes)
	C string `json:"c"` // ciphertext with the 16-byte Poly1305 tag
}

// KeyID is the lowercase hex of the first 8 bytes of SHA-256(public key).
// It lets a device that rotated its key pick the right private key, and it
// is the AEAD associated data.
func KeyID(pub []byte) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// ParsePublicKey decodes the device's public key as the app sends it
// (standard base64 of the 32 raw X25519 bytes).
func ParsePublicKey(b64 string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) != 32 {
		return nil, ErrPublicKey
	}
	if _, err := ecdh.X25519().NewPublicKey(raw); err != nil {
		return nil, ErrPublicKey
	}
	return raw, nil
}

func suite() (hpke.KDF, hpke.AEAD) { return hpke.HKDFSHA256(), hpke.ChaCha20Poly1305() }

// Seal encrypts plaintext to a device public key (32 raw bytes).
func Seal(pub, plaintext []byte) (Envelope, error) {
	if len(plaintext) > MaxPlaintext {
		return Envelope{}, ErrTooLarge
	}
	pk, err := ecdh.X25519().NewPublicKey(pub)
	if err != nil {
		return Envelope{}, ErrPublicKey
	}
	hpk, err := hpke.NewDHKEMPublicKey(pk)
	if err != nil {
		return Envelope{}, err
	}
	kdf, aead := suite()
	enc, s, err := hpke.NewSender(hpk, kdf, aead, []byte(Info))
	if err != nil {
		return Envelope{}, err
	}
	kid := KeyID(pub)
	ct, err := s.Seal([]byte(kid), plaintext)
	if err != nil {
		return Envelope{}, err
	}
	return Envelope{V: Version, K: kid, E: base64.StdEncoding.EncodeToString(enc), C: base64.StdEncoding.EncodeToString(ct)}, nil
}

// Open decrypts an envelope with the device private key.
func Open(priv *ecdh.PrivateKey, env Envelope) ([]byte, error) {
	if env.V != Version {
		return nil, ErrVersion
	}
	pub := priv.PublicKey().Bytes()
	kid := KeyID(pub)
	if env.K != kid {
		return nil, ErrKeyID
	}
	enc, err := base64.StdEncoding.DecodeString(env.E)
	if err != nil || len(enc) != 32 {
		return nil, ErrEnvelope
	}
	ct, err := base64.StdEncoding.DecodeString(env.C)
	if err != nil || len(ct) < 16 {
		return nil, ErrEnvelope
	}
	hsk, err := hpke.NewDHKEMPrivateKey(priv)
	if err != nil {
		return nil, err
	}
	kdf, aead := suite()
	r, err := hpke.NewRecipient(enc, hsk, kdf, aead, []byte(Info))
	if err != nil {
		return nil, err
	}
	return r.Open([]byte(kid), ct)
}

// GenerateKey makes a device key pair (the app does this with CryptoKit;
// servers only need it in tests).
func GenerateKey() (*ecdh.PrivateKey, error) { return ecdh.X25519().GenerateKey(rand.Reader) }

// Kind says what a notification is about.
type Kind string

const (
	KindEpisode  Kind = "episode"  // one new episode
	KindEpisodes Kind = "episodes" // several, grouped
	KindTest     Kind = "test"     // Settings > Notifications > Send test
	KindSync     Kind = "sync"     // background: something changed, sync
	KindEdgeJob  Kind = "edge_job" // background: a job offer for this device
)

// Payload is the plaintext JSON (docs/SPEC.md, "Payload format").
type Payload struct {
	Kind      Kind   `json:"kind"`
	Server    string `json:"server"`               // origin of the sending server, e.g. https://phon.example.org
	SentAt    int64  `json:"sent_at"`              // unix seconds
	Title     string `json:"title,omitempty"`      // alert kinds
	Body      string `json:"body,omitempty"`       // alert kinds
	EpisodeID int64  `json:"episode_id,omitempty"` // episode to open
	Thread    string `json:"thread,omitempty"`     // groups notifications: "show-<id>" or "inbox"
	URL       string `json:"url,omitempty"`        // path on the server to open, e.g. /episode/42
	Image     string `json:"image,omitempty"`      // artwork path on the server
	Job       string `json:"job,omitempty"`        // edge job id (edge_job)
}

// Validate checks the fields the app relies on and trims nothing silently.
func (p Payload) Validate() error {
	switch p.Kind {
	case KindEpisode, KindEpisodes, KindTest:
		if p.Title == "" {
			return errors.New("pushcrypto: alert payload needs a title")
		}
	case KindSync, KindEdgeJob:
	default:
		return fmt.Errorf("pushcrypto: unknown kind %q", p.Kind)
	}
	if p.Server == "" || p.SentAt == 0 {
		return errors.New("pushcrypto: server and sent_at are required")
	}
	for _, s := range []string{p.Title, p.Body, p.Thread, p.URL, p.Image, p.Server, p.Job} {
		if !utf8.ValidString(s) {
			return errors.New("pushcrypto: payload is not valid UTF-8")
		}
	}
	return nil
}

// Alert reports whether the kind is shown to the person (an alert push)
// rather than handled in the background.
func (k Kind) Alert() bool { return k == KindEpisode || k == KindEpisodes || k == KindTest }

// marshal encodes without HTML escaping (no \u003c for "<"), so text
// keeps its size and the plaintext reads as written.
func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// SealPayload validates, encodes and seals a payload, shortening the body
// if needed so it fits MaxPlaintext.
func SealPayload(pub []byte, p Payload) (Envelope, error) {
	if err := p.Validate(); err != nil {
		return Envelope{}, err
	}
	b, err := marshal(p)
	if err != nil {
		return Envelope{}, err
	}
	if len(b) > MaxPlaintext && p.Body != "" {
		// Binary search for the longest prefix of the body (in runes) that
		// fits once JSON-encoded, ending it with an ellipsis.
		orig := []rune(p.Body)
		fit := func(n int) ([]byte, error) {
			q := p
			q.Body = ""
			if n > 0 {
				q.Body = string(orig[:n]) + "…"
			}
			return marshal(q)
		}
		lo, hi := 0, len(orig)-1 // lo always fits (or is 0)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			mb, err := fit(mid)
			if err != nil {
				return Envelope{}, err
			}
			if len(mb) <= MaxPlaintext {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		if b, err = fit(lo); err != nil {
			return Envelope{}, err
		}
	}
	return Seal(pub, b)
}

// OpenPayload opens and decodes an envelope.
func OpenPayload(priv *ecdh.PrivateKey, env Envelope) (Payload, error) {
	b, err := Open(priv, env)
	if err != nil {
		return Payload{}, err
	}
	var p Payload
	if err := json.Unmarshal(b, &p); err != nil {
		return Payload{}, ErrEnvelope
	}
	return p, nil
}

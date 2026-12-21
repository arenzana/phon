// SPDX-License-Identifier: AGPL-3.0-or-later
// Shared with the push relay; keep in step with its specification.

package pushcrypto

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRoundTrip(t *testing.T) {
	priv, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	pub := priv.PublicKey().Bytes()
	msg := []byte(`{"kind":"test","title":"hi"}`)
	env, err := Seal(pub, msg)
	if err != nil {
		t.Fatal(err)
	}
	if env.V != 1 || env.K != KeyID(pub) || len(env.K) != 16 {
		t.Fatalf("envelope header: %+v", env)
	}
	enc, _ := base64.StdEncoding.DecodeString(env.E)
	ct, _ := base64.StdEncoding.DecodeString(env.C)
	if len(enc) != 32 || len(ct) != len(msg)+16 {
		t.Fatalf("sizes enc=%d ct=%d", len(enc), len(ct))
	}
	got, err := Open(priv, env)
	if err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("open: %q %v", got, err)
	}
	// Sealing is randomized.
	env2, _ := Seal(pub, msg)
	if env2.E == env.E || env2.C == env.C {
		t.Fatal("two seals produced the same envelope")
	}
}

func TestOpenFailures(t *testing.T) {
	priv, _ := GenerateKey()
	other, _ := GenerateKey()
	pub := priv.PublicKey().Bytes()
	env, _ := Seal(pub, []byte("hello"))

	if _, err := Open(other, env); !errors.Is(err, ErrKeyID) {
		t.Fatalf("other key: %v", err)
	}
	// Other key but with its kid forced: must fail authentication.
	forged := env
	forged.K = KeyID(other.PublicKey().Bytes())
	if _, err := Open(other, forged); err == nil {
		t.Fatal("wrong recipient opened")
	}
	tampered := env
	ct, _ := base64.StdEncoding.DecodeString(env.C)
	ct[0] ^= 1
	tampered.C = base64.StdEncoding.EncodeToString(ct)
	if _, err := Open(priv, tampered); err == nil {
		t.Fatal("tampered ciphertext opened")
	}
	v2 := env
	v2.V = 2
	if _, err := Open(priv, v2); !errors.Is(err, ErrVersion) {
		t.Fatalf("v2: %v", err)
	}
	bad := env
	bad.E = "!!"
	if _, err := Open(priv, bad); !errors.Is(err, ErrEnvelope) {
		t.Fatalf("bad enc: %v", err)
	}
	short := env
	short.C = base64.StdEncoding.EncodeToString([]byte("tiny"))
	if _, err := Open(priv, short); !errors.Is(err, ErrEnvelope) {
		t.Fatalf("short ct: %v", err)
	}
}

func TestWrongAAD(t *testing.T) {
	// Seal by hand with a different aad: Open (aad = kid) must refuse it.
	priv, _ := GenerateKey()
	pub := priv.PublicKey().Bytes()
	env, err := sealWithAAD(pub, []byte("x"), []byte("0000000000000000"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(priv, env); err == nil {
		t.Fatal("wrong aad opened")
	}
}

func TestParsePublicKey(t *testing.T) {
	priv, _ := GenerateKey()
	pub := priv.PublicKey().Bytes()
	got, err := ParsePublicKey(base64.StdEncoding.EncodeToString(pub))
	if err != nil || !bytes.Equal(got, pub) {
		t.Fatalf("parse: %v", err)
	}
	for _, s := range []string{"", "abc", base64.StdEncoding.EncodeToString(make([]byte, 31)), base64.RawURLEncoding.EncodeToString(pub) + "-_"} {
		if _, err := ParsePublicKey(s); !errors.Is(err, ErrPublicKey) {
			t.Errorf("ParsePublicKey(%q) = %v", s, err)
		}
	}
	// The all-zero point is rejected by ecdh? It is a valid encoding; X25519
	// rejects it only at exchange time. Seal must then fail cleanly.
	if _, err := Seal(make([]byte, 32), []byte("x")); err == nil {
		t.Error("sealing to the zero key succeeded")
	}
	if _, err := Seal(make([]byte, 31), []byte("x")); !errors.Is(err, ErrPublicKey) {
		t.Error("short key accepted")
	}
}

func TestTooLarge(t *testing.T) {
	priv, _ := GenerateKey()
	if _, err := Seal(priv.PublicKey().Bytes(), make([]byte, MaxPlaintext+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
	if _, err := Seal(priv.PublicKey().Bytes(), make([]byte, MaxPlaintext)); err != nil {
		t.Fatal(err)
	}
}

func basePayload() Payload {
	return Payload{Kind: KindEpisode, Server: "https://phon.example.org", SentAt: 1766234567, Title: "The Daily", Body: "Tuesday", EpisodeID: 4821, Thread: "show-17", URL: "/episode/4821"}
}

func TestSealPayloadShortens(t *testing.T) {
	priv, _ := GenerateKey()
	pub := priv.PublicKey().Bytes()
	for _, unit := range []string{"a", "é", "日本", "🎙️", "<&>"} {
		p := basePayload()
		p.Body = strings.Repeat(unit, 3000)
		env, err := SealPayload(pub, p)
		if err != nil {
			t.Fatalf("%q: %v", unit, err)
		}
		pt, err := Open(priv, env)
		if err != nil {
			t.Fatal(err)
		}
		if len(pt) > MaxPlaintext {
			t.Fatalf("%q: plaintext %d bytes", unit, len(pt))
		}
		var got Payload
		if err := json.Unmarshal(pt, &got); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(got.Body, "…") || !utf8.ValidString(got.Body) || len(got.Body) < 1000 {
			t.Fatalf("%q: body %d bytes, suffix ok=%v", unit, len(got.Body), strings.HasSuffix(got.Body, "…"))
		}
		if got.Title != p.Title || got.EpisodeID != p.EpisodeID {
			t.Fatal("other fields changed")
		}
	}
	// Exactly one byte over: must terminate.
	p := basePayload()
	b, _ := json.Marshal(p)
	p.Body += strings.Repeat("x", MaxPlaintext-len(b)+1)
	if _, err := SealPayload(pub, p); err != nil {
		t.Fatal(err)
	}
	// A title alone too large cannot be shortened.
	p = basePayload()
	p.Body = ""
	p.Title = strings.Repeat("t", MaxPlaintext)
	if _, err := SealPayload(pub, p); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("huge title: %v", err)
	}
}

func TestValidate(t *testing.T) {
	ok := []Payload{basePayload(), {Kind: KindSync, Server: "https://s", SentAt: 1}, {Kind: KindEdgeJob, Server: "https://s", SentAt: 1, Job: "j1"}, {Kind: KindTest, Server: "https://s", SentAt: 1, Title: "Test"}}
	for _, p := range ok {
		if err := p.Validate(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	bad := []Payload{
		{Kind: "nope", Server: "https://s", SentAt: 1},
		{Kind: KindEpisode, Server: "https://s", SentAt: 1},                 // no title
		{Kind: KindSync, SentAt: 1},                                         // no server
		{Kind: KindSync, Server: "https://s"},                               // no sent_at
		{Kind: KindEpisodes, Server: "https://s", SentAt: 1, Title: "\xff"}, // bad UTF-8
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil {
			t.Errorf("%+v validated", p)
		}
	}
	if !KindEpisode.Alert() || !KindEpisodes.Alert() || !KindTest.Alert() || KindSync.Alert() || KindEdgeJob.Alert() {
		t.Error("Alert() wrong")
	}
}

func TestOpenPayload(t *testing.T) {
	priv, _ := GenerateKey()
	env, err := SealPayload(priv.PublicKey().Bytes(), basePayload())
	if err != nil {
		t.Fatal(err)
	}
	got, err := OpenPayload(priv, env)
	if err != nil || got != basePayload() {
		t.Fatalf("%+v %v", got, err)
	}
	notJSON, _ := Seal(priv.PublicKey().Bytes(), []byte("not json"))
	if _, err := OpenPayload(priv, notJSON); !errors.Is(err, ErrEnvelope) {
		t.Fatal(err)
	}
}

func TestKeyIDKnown(t *testing.T) {
	// SHA-256 of 32 zero bytes starts 66687aadf862bd77.
	if got := KeyID(make([]byte, 32)); got != "66687aadf862bd77" {
		t.Fatal(got)
	}
}

func sealWithAAD(pub, pt, aad []byte) (Envelope, error) {
	pk, _ := ecdh.X25519().NewPublicKey(pub)
	hpk, _ := hpke.NewDHKEMPublicKey(pk)
	enc, s, err := hpke.NewSender(hpk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), []byte(Info))
	if err != nil {
		return Envelope{}, err
	}
	ct, err := s.Seal(aad, pt)
	return Envelope{V: 1, K: KeyID(pub), E: base64.StdEncoding.EncodeToString(enc), C: base64.StdEncoding.EncodeToString(ct)}, err
}

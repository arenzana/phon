// SPDX-License-Identifier: AGPL-3.0-or-later

package push

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// decrypt is the receiving browser's side of RFC 8291, written separately
// from encrypt so a mistake in one does not hide in the other.
func decrypt(t *testing.T, body []byte, ua *ecdh.PrivateKey, authSecret []byte) []byte {
	t.Helper()
	salt, rs, idLen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != 4096 || idLen != 65 {
		t.Fatalf("header: rs=%d idlen=%d", rs, idLen)
	}
	asPubBytes := body[21 : 21+idLen]
	asPub, err := ecdh.P256().NewPublicKey(asPubBytes)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := ua.ECDH(asPub)
	info := "WebPush: info\x00" + string(ua.PublicKey().Bytes()) + string(asPubBytes)
	ikm, _ := hkdf.Key(sha256.New, shared, authSecret, info, 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[21+idLen:], nil)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if plain[len(plain)-1] != 0x02 {
		t.Fatalf("padding delimiter %x", plain[len(plain)-1])
	}
	return plain[:len(plain)-1]
}

func TestSend(t *testing.T) {
	keys, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	authSecret := make([]byte, 16)
	rand.Read(authSecret)

	var got []byte
	var hdr http.Header
	status := 201
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		hdr = r.Header.Clone()
		w.WriteHeader(status)
	}))
	defer srv.Close()

	s, err := NewSender(keys, "https://phon.example", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if s.PublicKey() != keys.Public {
		t.Fatal("public key mismatch")
	}
	endpoint := srv.URL + "/push/SECRET-CAPABILITY"
	msg := []byte(`{"title":"Connected","body":"633: Alive, but Empty"}`)
	res, err := s.Send(context.Background(), endpoint, b64.EncodeToString(ua.PublicKey().Bytes()), b64.EncodeToString(authSecret), msg, Options{Topic: "inbox", Urgency: "normal"})
	if err != nil || !res.OK {
		t.Fatalf("send: %+v %v", res, err)
	}
	if string(decrypt(t, got, ua, authSecret)) != string(msg) {
		t.Fatal("round trip changed the message")
	}
	// An oversized message is this message's fault, not the subscription's.
	oversized := []byte(`{"title":"` + strings.Repeat("x", 5000) + `"}`)
	if res, err := s.Send(context.Background(), endpoint, b64.EncodeToString(ua.PublicKey().Bytes()), b64.EncodeToString(authSecret), oversized, Options{}); err == nil || res.Gone {
		t.Fatalf("oversized: %+v %v", res, err)
	}
	if c := clip(strings.Repeat("é", 300), 200); len([]rune(c)) != 200 || !strings.HasSuffix(c, "…") {
		t.Fatalf("clip: %d runes", len([]rune(c)))
	}
	if hdr.Get("Content-Encoding") != "aes128gcm" || hdr.Get("TTL") != "86400" || hdr.Get("Topic") != "inbox" {
		t.Fatalf("headers: %v", hdr)
	}
	// VAPID: "vapid t=<jwt>, k=<public key>", signed with ES256 by our key, audience = the push service origin
	a := hdr.Get("Authorization")
	if !strings.HasPrefix(a, "vapid t=") || !strings.HasSuffix(a, ", k="+keys.Public) {
		t.Fatalf("authorization: %s", a)
	}
	jwt := strings.TrimSuffix(strings.TrimPrefix(a, "vapid t="), ", k="+keys.Public)
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt: %s", jwt)
	}
	var claims struct {
		Aud, Sub string
		Exp      int64
	}
	raw, _ := b64.DecodeString(parts[1])
	json.Unmarshal(raw, &claims)
	if claims.Aud != srv.URL || claims.Sub != "https://phon.example" || claims.Exp < time.Now().Unix() || claims.Exp > time.Now().Add(24*time.Hour).Unix() {
		t.Fatalf("claims: %+v", claims)
	}
	sig, _ := b64.DecodeString(parts[2])
	pub, _ := b64.DecodeString(keys.Public)
	pk, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pub)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pk, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("VAPID signature does not verify")
	}

	// a gone subscription is reported as such, and the endpoint never leaks into errors
	status = 410
	res, err = s.Send(context.Background(), endpoint, b64.EncodeToString(ua.PublicKey().Bytes()), b64.EncodeToString(authSecret), msg, Options{})
	if err == nil || !res.Gone || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("gone: %+v %v", res, err)
	}
	// bad inputs
	if _, err := s.Send(context.Background(), endpoint, "nope", b64.EncodeToString(authSecret), msg, Options{}); err == nil {
		t.Fatal("bad key accepted")
	}
	if _, err := s.Send(context.Background(), "http://plain.example/x", b64.EncodeToString(ua.PublicKey().Bytes()), b64.EncodeToString(authSecret), msg, Options{}); err == nil {
		t.Fatal("http endpoint accepted")
	}
	if _, err := encrypt(make([]byte, MaxPayload+1), b64.EncodeToString(ua.PublicKey().Bytes()), b64.EncodeToString(authSecret), nil, nil); err == nil {
		t.Fatal("oversized payload accepted")
	}
	if _, err := NewSender(Keys{Public: keys.Public, Private: b64.EncodeToString(make([]byte, 32))}, "", nil); err == nil {
		t.Fatal("mismatched keys accepted")
	}
}

// RFC 8291, Appendix A: the worked example. Fixed keys and salt must give
// exactly the published ciphertext.
func TestRFC8291Vector(t *testing.T) {
	asPriv, _ := b64.DecodeString("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	ephemeral, err := ecdh.P256().NewPrivateKey(asPriv)
	if err != nil {
		t.Fatal(err)
	}
	salt, _ := b64.DecodeString("DGv6ra1nlYgDCS1FRnbzlw")
	body, err := encrypt([]byte("When I grow up, I want to be a watermelon"),
		"BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "BTBZMqHH6r4Tts7J_aSIgg", salt, ephemeral)
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if got := b64.EncodeToString(body); got != want {
		t.Fatalf("RFC 8291 vector mismatch:\n got %s\nwant %s", got, want)
	}
}

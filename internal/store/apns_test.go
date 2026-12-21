// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAPNsDevices(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	alice, _ := s.CreateUser("alice", false)
	bob, _ := s.CreateUser("bob", false)
	tok := strings.Repeat("ab", 32)

	for _, bad := range [][3]string{{"zz", "sandbox", "ios"}, {tok, "dev", "ios"}, {tok, "sandbox", "android"}} {
		if err := s.PutAPNsDevice(alice, bad[0], bad[1], "fm.phon.app", "x", bad[2], nil); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	if err := s.PutAPNsDevice(alice, strings.ToUpper(tok), "sandbox", "fm.phon.app", "Alice's iPhone", "", nil); err != nil {
		t.Fatal(err)
	}
	ds, _ := s.APNsDevices(alice)
	if len(ds) != 1 || ds[0].Token != tok || ds[0].Platform != "ios" || ds[0].Environment != "sandbox" {
		t.Fatalf("devices: %+v", ds)
	}
	// the token is sealed at rest
	var raw []byte
	s.db.QueryRow(`SELECT token_enc FROM apns_devices`).Scan(&raw)
	if strings.Contains(string(raw), tok) {
		t.Fatal("token stored in clear")
	}
	// same token, another user: it moves (idempotent per token)
	if err := s.PutAPNsDevice(bob, tok, "production", "fm.phon.app", "Bob's iPhone", "ios", nil); err != nil {
		t.Fatal(err)
	}
	if ds, _ := s.APNsDevices(alice); len(ds) != 0 {
		t.Fatalf("token stayed with alice: %+v", ds)
	}
	ds, _ = s.APNsDevices(bob)
	if len(ds) != 1 || ds[0].Environment != "production" {
		t.Fatalf("bob: %+v", ds)
	}
	s.APNsResult(ds[0].ID, false, true)
	if ds, _ := s.APNsDevices(bob); len(ds) != 0 {
		t.Fatal("gone token not removed")
	}
	s.PutAPNsDevice(bob, tok, "production", "", "", "macos", nil)
	if err := s.DeleteAPNsDevice(bob, strings.ToUpper(tok)); err != nil {
		t.Fatal(err)
	}
	if ds, _ := s.APNsDevices(bob); len(ds) != 0 {
		t.Fatal("not deleted")
	}
}

func TestAPNsPushKeys(t *testing.T) {
	s := testStore(t)
	u, _ := s.CreateUser("ana", false)
	tok := strings.Repeat("ef", 32)
	k1, k2 := []byte(strings.Repeat("a", 32)), []byte(strings.Repeat("b", 32))
	if err := s.PutAPNsDevice(u, tok, "production", "", "iPad", "ipados", k1); err != nil {
		t.Fatalf("ipados refused: %v", err)
	}
	if err := s.PutAPNsDevice(u, tok, "production", "", "iPad", "ipados", []byte("short")); err == nil {
		t.Fatal("bad key accepted")
	}
	check := func(want []byte) {
		t.Helper()
		ds, _ := s.APNsDevices(u)
		if len(ds) != 1 || string(ds[0].PushKey) != string(want) || !ds[0].Encrypted || len(ds[0].PushKeyID) != 16 {
			t.Fatalf("devices %+v", ds)
		}
	}
	check(k1)
	s.PutAPNsDevice(u, tok, "production", "", "iPad", "ipados", k2) // the app rotated its key
	check(k2)
	s.PutAPNsDevice(u, tok, "production", "", "iPad", "ipados", nil) // no key sent: kept
	check(k2)
}

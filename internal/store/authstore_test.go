// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"phon/internal/auth"
)

func TestAuthStore(t *testing.T) {
	s := testStore(t)
	a := s.Auth()
	ctx := context.Background()
	now := time.Now()
	user := func(name string, n byte) auth.User {
		return auth.User{Name: name, Handle: []byte{n, 1, 2, 3}, IsAdmin: n == 1, CreatedAt: now}
	}
	cred := func(n byte) auth.Credential {
		return auth.Credential{CredentialID: []byte{9, n}, Name: "key", Data: []byte(`{}`), CreatedAt: now}
	}

	if has, _ := a.HasUsers(ctx); has {
		t.Fatal("fresh store has users")
	}
	admin, err := a.CreateFirstUser(ctx, user("admin", 1), cred(1))
	must(t, err)
	if admin.ID == 0 || !admin.IsAdmin {
		t.Fatalf("admin: %+v", admin)
	}
	if _, err := a.CreateFirstUser(ctx, user("second", 2), cred(2)); !errors.Is(err, auth.ErrUsersExist) {
		t.Fatalf("second first user: %v", err)
	}
	if u, err := a.UserByHandle(ctx, []byte{1, 1, 2, 3}); err != nil || u.ID != admin.ID {
		t.Fatalf("by handle: %+v %v", u, err)
	}
	if _, err := a.UserByHandle(ctx, []byte{7}); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("unknown handle: %v", err)
	}

	// invites: single use even under a race, expiry respected, a credential collision leaves the invite unused
	inv, err := a.CreateInvite(ctx, auth.Invite{CodeHash: "h1", CreatedBy: admin.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)})
	must(t, err)
	if _, err := a.CreateInvitedUser(ctx, "h1", now, user("dup", 3), ptr(cred(1))); !errors.Is(err, auth.ErrCredentialExists) {
		t.Fatalf("credential collision: %v", err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := a.CreateInvitedUser(ctx, "h1", now, user("racer", byte(10+i)), ptr(cred(byte(10+i))))
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				wins++
			} else if !errors.Is(err, auth.ErrInviteInvalid) {
				t.Errorf("racer: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d users created from one invite", wins)
	}
	got, err := a.InviteByHash(ctx, "h1")
	must(t, err)
	if got.ID != inv.ID || got.UsedBy == 0 || got.UsedAt.IsZero() {
		t.Fatalf("invite after use: %+v", got)
	}
	a.CreateInvite(ctx, auth.Invite{CodeHash: "old", CreatedBy: admin.ID, CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(-time.Hour)})
	if _, err := a.CreateInvitedUser(ctx, "old", now, user("late", 30), ptr(cred(30))); !errors.Is(err, auth.ErrInviteInvalid) {
		t.Fatalf("expired invite: %v", err)
	}
	if list, _ := a.ListInvites(ctx); len(list) != 2 || list[0].CodeHash != "h1" {
		t.Fatalf("invites: %+v", list)
	}

	// credentials: add, rename, update, never delete the last, never touch another user's
	creds, _ := a.CredentialsByUser(ctx, admin.ID)
	if len(creds) != 1 {
		t.Fatalf("creds: %+v", creds)
	}
	if err := a.DeleteCredential(ctx, admin.ID, creds[0].ID); !errors.Is(err, auth.ErrLastCredential) {
		t.Fatalf("deleted last credential: %v", err)
	}
	c2 := cred(40)
	c2.UserID = admin.ID
	c2, err = a.AddCredential(ctx, c2)
	must(t, err)
	if _, err := a.AddCredential(ctx, c2); !errors.Is(err, auth.ErrCredentialExists) {
		t.Fatalf("duplicate credential: %v", err)
	}
	ghost := cred(41)
	ghost.UserID = 9999
	if _, err := a.AddCredential(ctx, ghost); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("credential for unknown user: %v", err)
	}
	if err := a.RenameCredential(ctx, 9999, c2.ID, "x"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("renamed another user's credential: %v", err)
	}
	must(t, a.RenameCredential(ctx, admin.ID, c2.ID, "Laptop"))
	must(t, a.UpdateCredentialData(ctx, admin.ID, c2.ID, []byte(`{"n":1}`), now))
	must(t, a.DeleteCredential(ctx, admin.ID, creds[0].ID))
	creds, _ = a.CredentialsByUser(ctx, admin.ID)
	if len(creds) != 1 || creds[0].Name != "Laptop" || string(creds[0].Data) != `{"n":1}` || creds[0].LastUsedAt.IsZero() {
		t.Fatalf("creds after edits: %+v", creds)
	}

	// sessions
	must(t, a.CreateSession(ctx, auth.Session{TokenHash: "t1", UserID: admin.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}))
	must(t, a.CreateSession(ctx, auth.Session{TokenHash: "t2", UserID: admin.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(-time.Minute)}))
	sess, u, err := a.SessionUser(ctx, "t1")
	must(t, err)
	if u.ID != admin.ID || !u.IsAdmin || sess.ExpiresAt.Before(now) {
		t.Fatalf("session: %+v %+v", sess, u)
	}
	must(t, a.TouchSession(ctx, "t1", now, now.Add(48*time.Hour)))
	if n, _ := a.DeleteExpiredSessions(ctx, now); n != 1 {
		t.Fatalf("expired sessions deleted: %d", n)
	}
	must(t, a.DeleteSession(ctx, "t1"))
	must(t, a.DeleteSession(ctx, "t1"))
	if _, _, err := a.SessionUser(ctx, "t1"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("deleted session: %v", err)
	}
}

func TestDeviceCodesOneLiveLinkAndPruned(t *testing.T) {
	s := testStore(t)
	a := s.Auth()
	ctx := context.Background()
	u, _ := s.CreateUser("u", true)
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	mk := func(hash, kind string, at time.Time) {
		if _, err := a.CreateDeviceCode(ctx, auth.DeviceCode{CodeHash: hash, Kind: kind, UserID: u, CreatedAt: at, ExpiresAt: at.Add(10 * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	mk("old", auth.KindLink, old)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func() { defer wg.Done(); mk(fmt.Sprint("new", i), auth.KindLink, now) }()
	}
	wg.Wait()
	var live, total int
	s.db.QueryRow(`SELECT count(*) FROM device_codes WHERE expires_at > ?`, now.UnixMilli()).Scan(&live)
	s.db.QueryRow(`SELECT count(*) FROM device_codes`).Scan(&total)
	if live != 1 || total != 6 {
		t.Fatalf("live %d (want 1), rows %d (want 6: the two-day-old code pruned)", live, total)
	}
}

func TestInviteStaysUsedAfterItsAccountGoes(t *testing.T) {
	s := testStore(t)
	a := s.Auth()
	ctx := context.Background()
	now := time.Now()
	admin, _ := s.CreateUser("admin", true)
	var u auth.User
	_, err := a.CreateInvite(ctx, auth.Invite{CodeHash: "h", CreatedBy: admin, CreatedAt: now, ExpiresAt: now.Add(time.Hour)})
	must(t, err)
	u, err = a.CreateInvitedUser(ctx, "h", now, auth.User{Name: "b", Handle: []byte{7}, CreatedAt: now}, nil)
	must(t, err)
	must(t, s.DeleteUser(u.ID))
	inv, err := a.InviteByHash(ctx, "h")
	if err != nil || !inv.Used() {
		t.Fatalf("invite after its account was deleted: %+v %v", inv, err)
	}
}

func TestRetranscriptionClearsSpeakerNames(t *testing.T) {
	s := testStore(t)
	now := time.Now()
	show, _, _ := s.EnsureShow("https://example.com/feed")
	res, _ := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{ep(1, now)}, Next: now})
	e := res.NewEpisodes[0]
	segs := []byte(`[{"start":0,"end":1,"text":"Hi.","speaker":"s1"}]`)
	must(t, s.PutTranscript(e, TranscriptSTT, "voz", "en", segs))
	must(t, s.PutSpeakers(e, TranscriptSTT, nil, segs, map[string]SpeakerName{"s1": {Name: "Ana"}}))
	must(t, s.PutTranscript(e, TranscriptSTT, "voz", "en", []byte(`[{"start":0,"end":1,"text":"Hello.","speaker":"s1"}]`)))
	var sp string
	s.db.QueryRow(`SELECT speakers FROM transcripts WHERE episode_id = ?`, e).Scan(&sp)
	if sp != "{}" {
		t.Fatalf("old names kept: %s", sp)
	}
}

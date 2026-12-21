// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"phon/internal/auth"
)

func TestAccessCodeStore(t *testing.T) {
	s := testStore(t)
	a := s.Auth()
	ctx := context.Background()
	now := time.UnixMilli(time.Now().UnixMilli())
	admin, _ := s.CreateUser("admin", true)
	review, _ := s.CreateUser("Review", false)

	if _, err := a.CreateAccessCode(ctx, auth.AccessCode{CodeHash: "x", UserID: 999, CreatedAt: now}); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("code for a missing user: %v", err)
	}
	c, err := a.CreateAccessCode(ctx, auth.AccessCode{CodeHash: "h1", UserID: review, Label: "App Review", CreatedBy: admin, CreatedAt: now, ExpiresAt: now.Add(time.Hour)})
	must(t, err)
	got, err := a.AccessCodeByHash(ctx, "h1")
	must(t, err)
	if got.ID != c.ID || got.UserID != review || got.AccountName != "Review" || got.Label != "App Review" || got.CreatedBy != admin || !got.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("round trip: %+v", got)
	}
	// the name follows the account
	must(t, s.UpdateUser(review, UserPatch{Name: ptr("Reviewer")}))
	got, _ = a.AccessCodeByHash(ctx, "h1")
	if got.AccountName != "Reviewer" {
		t.Fatalf("name after rename: %q", got.AccountName)
	}
	must(t, a.TouchAccessCode(ctx, c.ID, now, "Safari"))
	must(t, a.RevokeAccessCode(ctx, c.ID, now))
	must(t, a.RevokeAccessCode(ctx, c.ID, now.Add(time.Hour))) // already revoked: kept as is
	if err := a.RevokeAccessCode(ctx, 999, now); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("revoke missing: %v", err)
	}
	got, _ = a.AccessCodeByHash(ctx, "h1")
	if got.Uses != 1 || got.LastUsedUA != "Safari" || !got.LastUsedAt.Equal(now) || !got.RevokedAt.Equal(now) {
		t.Fatalf("after use and revoke: %+v", got)
	}

	// a code that creates its account: once, and not when expired or bound
	_, err = a.CreateAccessCode(ctx, auth.AccessCode{CodeHash: "h2", AccountName: "appreview", CreatedAt: now})
	must(t, err)
	_, err = a.CreateAccessCode(ctx, auth.AccessCode{CodeHash: "h3", AccountName: "late", CreatedAt: now, ExpiresAt: now.Add(time.Minute)})
	must(t, err)
	u, err := a.CreateCodeUser(ctx, "h2", now, "app", auth.User{Name: "appreview", Handle: []byte{5}, CreatedAt: now}, nil)
	must(t, err)
	if _, err := a.CreateCodeUser(ctx, "h2", now, "app", auth.User{Name: "appreview", Handle: []byte{6}, CreatedAt: now}, nil); !errors.Is(err, auth.ErrAccessCodeInvalid) {
		t.Fatalf("second creation: %v", err)
	}
	if _, err := a.CreateCodeUser(ctx, "h3", now.Add(time.Minute), "", auth.User{Name: "late", Handle: []byte{7}, CreatedAt: now}, nil); !errors.Is(err, auth.ErrAccessCodeInvalid) {
		t.Fatalf("expired creation: %v", err)
	}
	got, _ = a.AccessCodeByHash(ctx, "h2")
	if got.UserID != u.ID || got.Uses != 1 {
		t.Fatalf("not bound: %+v", got)
	}
	list, err := a.ListAccessCodes(ctx)
	must(t, err)
	if len(list) != 3 || list[0].CodeHash != "h3" {
		t.Fatalf("list: %+v", list)
	}

	// deleting the account takes its codes along
	must(t, s.DeleteUser(u.ID))
	if _, err := a.AccessCodeByHash(ctx, "h2"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("code outlived its account: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

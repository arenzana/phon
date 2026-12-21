// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"errors"
	"time"
)

// Errors a Store returns. Implementations must return exactly these (or wrap
// them so errors.Is matches); the service maps them to HTTP responses.
var (
	// ErrNotFound: the user, credential, invite or session does not exist
	// (or does not belong to the given user).
	ErrNotFound = errors.New("auth: not found")
	// ErrUsersExist: CreateFirstUser was called while a user already exists.
	ErrUsersExist = errors.New("auth: users already exist")
	// ErrInviteInvalid: the invite is unknown, already used or expired.
	ErrInviteInvalid = errors.New("auth: invite invalid")
	// ErrCredentialExists: a credential with the same CredentialID is stored.
	ErrCredentialExists = errors.New("auth: credential already registered")
	// ErrLastCredential: deleting would leave the user without a passkey.
	ErrLastCredential = errors.New("auth: cannot delete the last credential")
	// ErrAccessCodeInvalid: the access code is unknown, revoked, expired, or
	// (CreateCodeUser) already bound to an account.
	ErrAccessCodeInvalid = errors.New("auth: access code invalid")
)

// User is an account. Names are display names: they are not unique and are
// never used to look an account up.
type User struct {
	ID      int64
	Name    string
	IsAdmin bool
	// Handle is the WebAuthn user handle: 32 random bytes fixed at
	// registration, stored inside every passkey of the user and returned by
	// the authenticator at sign-in. Unique per user, never changes.
	Handle    []byte
	CreatedAt time.Time
}

// Credential is one stored passkey.
type Credential struct {
	ID     int64 // store-assigned row id, used in the HTTP API
	UserID int64
	// CredentialID is the WebAuthn credential id (raw bytes). Globally unique.
	CredentialID []byte
	Name         string
	// Data is the go-webauthn credential record as JSON (public key, sign
	// count, flags, attestation). Opaque to the store; rewritten after every
	// sign-in.
	Data       []byte
	CreatedAt  time.Time
	LastUsedAt time.Time // zero until first used to sign in
}

// Invite lets one person register. Only the SHA-256 of the code is stored.
type Invite struct {
	ID        int64
	CodeHash  string // hex SHA-256 of the code; unique
	CreatedBy int64  // user id of the admin
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedBy    int64     // user id that consumed it; 0 while unused (or that account deleted)
	UsedAt    time.Time // zero while unused
}

// AccessCode is a long random code an admin hands to one person (App
// Review, someone who cannot use a passkey) to sign in as one account. Only
// the SHA-256 of the code is stored. A code is bound to an existing account
// (UserID set), or names an account that does not exist yet (UserID 0,
// AccountName set): its first use creates that account and binds the code
// to it, which is how a code satisfies the invite-only rule.
type AccessCode struct {
	ID       int64
	CodeHash string // hex SHA-256 of the code; unique
	UserID   int64  // bound account; 0 while the account does not exist yet
	// AccountName is the bound account's current name, or for an unbound
	// code the name the account will get.
	AccountName string
	Label       string // admin's note, such as "App Review"
	CreatedBy   int64  // admin's user id; 0 once that admin is deleted
	CreatedAt   time.Time
	ExpiresAt   time.Time // zero = never
	RevokedAt   time.Time // zero while usable
	LastUsedAt  time.Time // zero until first used
	LastUsedUA  string    // user agent of the last use, truncated
	Uses        int64
}

// Session is a signed-in browser or device. Only the SHA-256 of the token
// (the cookie value, or a device key) is stored.
type Session struct {
	ID         int64  // store-assigned, used in the HTTP API; ignored on input
	TokenHash  string // hex SHA-256 of the token; unique
	UserID     int64
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	// Kind is KindBrowser (a sliding session) or KindDevice (a device key
	// that does not expire until revoked).
	Kind      string
	Name      string // device name the person gave; may be empty
	Via       string // how it was made: passkey, invite, link, recovery, access_code
	UserAgent string // user agent at creation, truncated
}

// DeviceCode is a one-time code for an existing account, redeemed for a
// device key: KindLink (made by the person, "Link a device") or
// KindRecovery (made by an admin). Only the SHA-256 of the normalised code
// is stored.
type DeviceCode struct {
	ID        int64
	CodeHash  string
	Kind      string
	UserID    int64
	CreatedBy int64
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    time.Time // zero while unused
}

const (
	KindBrowser  = "browser"
	KindDevice   = "device"
	KindLink     = "link"
	KindRecovery = "recovery"
)

// Store is the persistence the auth service needs. All methods must be safe
// for concurrent use. Times are passed in by the service (never read the
// clock in the store), so expiry is testable.
type Store interface {
	// HasUsers reports whether at least one user exists.
	HasUsers(ctx context.Context) (bool, error)

	// CreateFirstUser atomically: fails with ErrUsersExist if any user
	// exists, otherwise inserts u (as given, including IsAdmin and Handle)
	// and c as its first credential. u.ID, c.ID and c.UserID are ignored on
	// input and assigned by the store. Returns the stored user.
	// ErrCredentialExists if c.CredentialID is already stored.
	CreateFirstUser(ctx context.Context, u User, c Credential) (User, error)

	// CreateInvitedUser atomically: finds the invite with CodeHash ==
	// inviteHash that is unused and has ExpiresAt after now (otherwise
	// ErrInviteInvalid, nothing written), inserts u (and c as its first
	// credential when c is not nil; nil for a device-key account), and marks
	// the invite UsedBy = new user id, UsedAt = now. Two concurrent calls
	// with the same invite: exactly one succeeds. ErrCredentialExists if
	// c.CredentialID is already stored (the invite then stays unused).
	CreateInvitedUser(ctx context.Context, inviteHash string, now time.Time, u User, c *Credential) (User, error)

	// UserByHandle returns the user with that WebAuthn handle, or ErrNotFound.
	UserByHandle(ctx context.Context, handle []byte) (User, error)

	// CredentialsByUser returns all credentials of the user, oldest first.
	// An unknown user yields an empty slice, not an error.
	CredentialsByUser(ctx context.Context, userID int64) ([]Credential, error)

	// AddCredential inserts c for the existing user c.UserID and returns it
	// with ID assigned. ErrCredentialExists if c.CredentialID is already
	// stored (for any user); ErrNotFound if the user does not exist.
	AddCredential(ctx context.Context, c Credential) (Credential, error)

	// UpdateCredentialData replaces Data and sets LastUsedAt = usedAt for
	// the credential (id, userID). ErrNotFound if there is no such row.
	UpdateCredentialData(ctx context.Context, userID, id int64, data []byte, usedAt time.Time) error

	// RenameCredential sets Name for the credential (id, userID).
	// ErrNotFound if id does not exist or belongs to another user.
	RenameCredential(ctx context.Context, userID, id int64, name string) error

	// DeleteCredential atomically deletes the credential (id, userID).
	// ErrNotFound if id does not exist or belongs to another user;
	// ErrLastCredential (nothing deleted) if it is the user's only one.
	DeleteCredential(ctx context.Context, userID, id int64) error

	// CreateInvite inserts inv (ID ignored on input) and returns it with ID
	// assigned.
	CreateInvite(ctx context.Context, inv Invite) (Invite, error)

	// InviteByHash returns the invite with that CodeHash whatever its state
	// (the service checks used/expired), or ErrNotFound.
	InviteByHash(ctx context.Context, codeHash string) (Invite, error)

	// ListInvites returns all invites, newest first.
	ListInvites(ctx context.Context) ([]Invite, error)

	// UserByID returns the user, or ErrNotFound.
	UserByID(ctx context.Context, id int64) (User, error)

	// CreateAccessCode inserts c (ID ignored on input; UserID 0 with
	// AccountName set for a code that creates its account) and returns it
	// with ID assigned. ErrNotFound if c.UserID is set and does not exist.
	CreateAccessCode(ctx context.Context, c AccessCode) (AccessCode, error)

	// AccessCodeByHash returns the code with that CodeHash whatever its
	// state (the service checks revoked/expired), or ErrNotFound.
	AccessCodeByHash(ctx context.Context, codeHash string) (AccessCode, error)

	// ListAccessCodes returns all codes, newest first.
	ListAccessCodes(ctx context.Context) ([]AccessCode, error)

	// RevokeAccessCode sets RevokedAt = now if it is not set yet.
	// ErrNotFound if there is no such code.
	RevokeAccessCode(ctx context.Context, id int64, now time.Time) error

	// TouchAccessCode records a successful use: LastUsedAt, LastUsedUA,
	// Uses + 1. A missing code is not an error.
	TouchAccessCode(ctx context.Context, id int64, now time.Time, ua string) error

	// CreateCodeUser atomically: finds the code with CodeHash == codeHash
	// that is unbound (UserID 0), not revoked and not expired at now
	// (otherwise ErrAccessCodeInvalid, nothing written), inserts u (and c as
	// its first credential when c is not nil), binds the code to the new
	// user and records the use (now, ua). ErrCredentialExists as in
	// CreateFirstUser.
	CreateCodeUser(ctx context.Context, codeHash string, now time.Time, ua string, u User, c *Credential) (User, error)

	// CreateSession inserts sess.
	CreateSession(ctx context.Context, sess Session) error

	// SessionUser returns the session with that TokenHash and its user
	// (one join), or ErrNotFound. It does not check expiry.
	SessionUser(ctx context.Context, tokenHash string) (Session, User, error)

	// TouchSession sets LastSeenAt and ExpiresAt. A missing session is not
	// an error.
	TouchSession(ctx context.Context, tokenHash string, lastSeenAt, expiresAt time.Time) error

	// DeleteSession removes the session. A missing session is not an error.
	DeleteSession(ctx context.Context, tokenHash string) error

	// DeleteExpiredSessions removes sessions with ExpiresAt <= now and
	// returns how many were removed.
	DeleteExpiredSessions(ctx context.Context, now time.Time) (int, error)

	// UserSessions returns the user's sessions, newest first, expired ones
	// included (the service filters).
	UserSessions(ctx context.Context, userID int64) ([]Session, error)

	// RenameUserSession sets Name of the session (id, userID); ErrNotFound
	// if there is no such session of that user.
	RenameUserSession(ctx context.Context, userID, id int64, name string) error

	// DeleteUserSession removes the session (id, userID) and returns its
	// TokenHash; ErrNotFound if there is no such session of that user.
	DeleteUserSession(ctx context.Context, userID, id int64) (string, error)

	// CreateDeviceCode inserts c (ID ignored) and returns it with ID set.
	// ErrNotFound if c.UserID does not exist.
	CreateDeviceCode(ctx context.Context, c DeviceCode) (DeviceCode, error)

	// ExpireDeviceCodes ends the user's unused codes of that kind (ExpiresAt
	// = now), so only the newest Link a device code works.
	ExpireDeviceCodes(ctx context.Context, userID int64, kind string, now time.Time) error

	// ConsumeDeviceCode atomically marks the code with that hash used
	// (UsedAt = now) if it is unused and ExpiresAt is after now, and returns
	// it; otherwise ErrAccessCodeInvalid and nothing changes.
	ConsumeDeviceCode(ctx context.Context, codeHash string, now time.Time) (DeviceCode, error)
}

// Used: the invite was redeemed (its account may have been deleted since).
func (i Invite) Used() bool { return i.UsedBy != 0 || !i.UsedAt.IsZero() }

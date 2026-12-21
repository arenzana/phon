// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"time"
)

// MemStore is an in-memory Store for tests and local development. Nothing
// survives a restart.
type MemStore struct {
	mu       sync.Mutex
	nextUser int64
	nextCred int64
	nextInv  int64
	users    []User
	creds    []Credential
	invites  []Invite
	codes    []AccessCode
	nextCode int64
	sessions map[string]Session

	nextSession, nextDeviceCode int64
	deviceCodes                 []DeviceCode
}

// NewMemStore returns an empty in-memory store.
func NewMemStore() *MemStore {
	return &MemStore{sessions: make(map[string]Session)}
}

var _ Store = (*MemStore)(nil)

func cloneUser(u User) User {
	u.Handle = bytes.Clone(u.Handle)
	return u
}

func cloneCred(c Credential) Credential {
	c.CredentialID = bytes.Clone(c.CredentialID)
	c.Data = bytes.Clone(c.Data)
	return c
}

func (m *MemStore) credExists(id []byte) bool {
	return slices.ContainsFunc(m.creds, func(c Credential) bool { return bytes.Equal(c.CredentialID, id) })
}

// insertUser appends u and c; the caller holds the lock and has checked
// that the credential id is free.
func (m *MemStore) insertUser(u User, c Credential) User {
	u = m.insertBareUser(u)
	m.nextCred++
	c = cloneCred(c)
	c.ID, c.UserID = m.nextCred, u.ID
	m.creds = append(m.creds, c)
	return cloneUser(u)
}

func (m *MemStore) insertBareUser(u User) User {
	m.nextUser++
	u = cloneUser(u)
	u.ID = m.nextUser
	m.users = append(m.users, u)
	return cloneUser(u)
}

func (m *MemStore) HasUsers(context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.users) > 0, nil
}

func (m *MemStore) CreateFirstUser(_ context.Context, u User, c Credential) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.users) > 0 {
		return User{}, ErrUsersExist
	}
	if m.credExists(c.CredentialID) {
		return User{}, ErrCredentialExists
	}
	return m.insertUser(u, c), nil
}

func (m *MemStore) CreateInvitedUser(_ context.Context, inviteHash string, now time.Time, u User, c *Credential) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.invites, func(inv Invite) bool { return inv.CodeHash == inviteHash })
	if i < 0 || m.invites[i].UsedBy != 0 || !m.invites[i].ExpiresAt.After(now) {
		return User{}, ErrInviteInvalid
	}
	if c != nil {
		if m.credExists(c.CredentialID) {
			return User{}, ErrCredentialExists
		}
		u = m.insertUser(u, *c)
	} else {
		u = m.insertBareUser(u)
	}
	m.invites[i].UsedBy, m.invites[i].UsedAt = u.ID, now
	return u, nil
}

func (m *MemStore) UserByHandle(_ context.Context, handle []byte) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, u := range m.users {
		if bytes.Equal(u.Handle, handle) {
			return cloneUser(u), nil
		}
	}
	return User{}, ErrNotFound
}

func (m *MemStore) userByID(id int64) (User, bool) {
	for _, u := range m.users {
		if u.ID == id {
			return cloneUser(u), true
		}
	}
	return User{}, false
}

func (m *MemStore) CredentialsByUser(_ context.Context, userID int64) ([]Credential, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Credential
	for _, c := range m.creds {
		if c.UserID == userID {
			out = append(out, cloneCred(c))
		}
	}
	return out, nil
}

func (m *MemStore) AddCredential(_ context.Context, c Credential) (Credential, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.userByID(c.UserID); !ok {
		return Credential{}, ErrNotFound
	}
	if m.credExists(c.CredentialID) {
		return Credential{}, ErrCredentialExists
	}
	m.nextCred++
	c = cloneCred(c)
	c.ID = m.nextCred
	m.creds = append(m.creds, c)
	return cloneCred(c), nil
}

func (m *MemStore) credIndex(userID, id int64) int {
	return slices.IndexFunc(m.creds, func(c Credential) bool { return c.ID == id && c.UserID == userID })
}

func (m *MemStore) UpdateCredentialData(_ context.Context, userID, id int64, data []byte, usedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.credIndex(userID, id)
	if i < 0 {
		return ErrNotFound
	}
	m.creds[i].Data, m.creds[i].LastUsedAt = bytes.Clone(data), usedAt
	return nil
}

func (m *MemStore) RenameCredential(_ context.Context, userID, id int64, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.credIndex(userID, id)
	if i < 0 {
		return ErrNotFound
	}
	m.creds[i].Name = name
	return nil
}

func (m *MemStore) DeleteCredential(_ context.Context, userID, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.credIndex(userID, id)
	if i < 0 {
		return ErrNotFound
	}
	n := 0
	for _, c := range m.creds {
		if c.UserID == userID {
			n++
		}
	}
	if n <= 1 {
		return ErrLastCredential
	}
	m.creds = slices.Delete(m.creds, i, i+1)
	return nil
}

func (m *MemStore) CreateInvite(_ context.Context, inv Invite) (Invite, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextInv++
	inv.ID = m.nextInv
	m.invites = append(m.invites, inv)
	return inv, nil
}

func (m *MemStore) InviteByHash(_ context.Context, codeHash string) (Invite, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inv := range m.invites {
		if inv.CodeHash == codeHash {
			return inv, nil
		}
	}
	return Invite{}, ErrNotFound
}

func (m *MemStore) ListInvites(context.Context) ([]Invite, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.invites)
	slices.Reverse(out)
	return out, nil
}

func (m *MemStore) CreateSession(_ context.Context, sess Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess.Kind == "" {
		sess.Kind = KindBrowser
	}
	m.nextSession++
	sess.ID = m.nextSession
	m.sessions[sess.TokenHash] = sess
	return nil
}

func (m *MemStore) UserSessions(_ context.Context, userID int64) ([]Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Session
	for _, s := range m.sessions {
		if s.UserID == userID {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Session) int { return int(b.ID - a.ID) })
	return out, nil
}

func (m *MemStore) sessionByID(userID, id int64) (string, bool) {
	for h, s := range m.sessions {
		if s.ID == id && s.UserID == userID {
			return h, true
		}
	}
	return "", false
}

func (m *MemStore) RenameUserSession(_ context.Context, userID, id int64, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.sessionByID(userID, id)
	if !ok {
		return ErrNotFound
	}
	s := m.sessions[h]
	s.Name = name
	m.sessions[h] = s
	return nil
}

func (m *MemStore) DeleteUserSession(_ context.Context, userID, id int64) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.sessionByID(userID, id)
	if !ok {
		return "", ErrNotFound
	}
	delete(m.sessions, h)
	return h, nil
}

func (m *MemStore) CreateDeviceCode(_ context.Context, c DeviceCode) (DeviceCode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.userByID(c.UserID); !ok {
		return c, ErrNotFound
	}
	if c.Kind == KindLink { // as the SQL store: one live link code per account
		for i, o := range m.deviceCodes {
			if o.UserID == c.UserID && o.Kind == KindLink && o.UsedAt.IsZero() && o.ExpiresAt.After(c.CreatedAt) {
				m.deviceCodes[i].ExpiresAt = c.CreatedAt
			}
		}
	}
	m.nextDeviceCode++
	c.ID = m.nextDeviceCode
	m.deviceCodes = append(m.deviceCodes, c)
	return c, nil
}

func (m *MemStore) ExpireDeviceCodes(_ context.Context, userID int64, kind string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, c := range m.deviceCodes {
		if c.UserID == userID && c.Kind == kind && c.UsedAt.IsZero() && c.ExpiresAt.After(now) {
			m.deviceCodes[i].ExpiresAt = now
		}
	}
	return nil
}

func (m *MemStore) ConsumeDeviceCode(_ context.Context, codeHash string, now time.Time) (DeviceCode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.deviceCodes, func(c DeviceCode) bool { return c.CodeHash == codeHash })
	if i < 0 || !m.deviceCodes[i].UsedAt.IsZero() || !m.deviceCodes[i].ExpiresAt.After(now) {
		return DeviceCode{}, ErrAccessCodeInvalid
	}
	if _, ok := m.userByID(m.deviceCodes[i].UserID); !ok {
		return DeviceCode{}, ErrAccessCodeInvalid
	}
	m.deviceCodes[i].UsedAt = now
	return m.deviceCodes[i], nil
}

func (m *MemStore) SessionUser(_ context.Context, tokenHash string) (Session, User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[tokenHash]
	if !ok {
		return Session{}, User{}, ErrNotFound
	}
	u, ok := m.userByID(sess.UserID)
	if !ok {
		return Session{}, User{}, ErrNotFound
	}
	return sess, u, nil
}

func (m *MemStore) TouchSession(_ context.Context, tokenHash string, lastSeenAt, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess, ok := m.sessions[tokenHash]; ok {
		sess.LastSeenAt, sess.ExpiresAt = lastSeenAt, expiresAt
		m.sessions[tokenHash] = sess
	}
	return nil
}

func (m *MemStore) DeleteSession(_ context.Context, tokenHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, tokenHash)
	return nil
}

func (m *MemStore) DeleteExpiredSessions(_ context.Context, now time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for h, sess := range m.sessions {
		if !sess.ExpiresAt.After(now) {
			delete(m.sessions, h)
			n++
		}
	}
	return n, nil
}

func (m *MemStore) UserByID(_ context.Context, id int64) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u, ok := m.userByID(id); ok {
		return u, nil
	}
	return User{}, ErrNotFound
}

// withName fills AccountName from the bound user; the caller holds the lock.
func (m *MemStore) withName(c AccessCode) AccessCode {
	if c.UserID != 0 {
		if u, ok := m.userByID(c.UserID); ok {
			c.AccountName = u.Name
		}
	}
	return c
}

func (m *MemStore) CreateAccessCode(_ context.Context, c AccessCode) (AccessCode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.UserID != 0 {
		if _, ok := m.userByID(c.UserID); !ok {
			return AccessCode{}, ErrNotFound
		}
	}
	m.nextCode++
	c.ID = m.nextCode
	m.codes = append(m.codes, c)
	return m.withName(c), nil
}

func (m *MemStore) AccessCodeByHash(_ context.Context, codeHash string) (AccessCode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.codes {
		if c.CodeHash == codeHash {
			return m.withName(c), nil
		}
	}
	return AccessCode{}, ErrNotFound
}

func (m *MemStore) ListAccessCodes(context.Context) ([]AccessCode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]AccessCode, 0, len(m.codes))
	for i := len(m.codes) - 1; i >= 0; i-- {
		out = append(out, m.withName(m.codes[i]))
	}
	return out, nil
}

func (m *MemStore) codeIndex(id int64) int {
	return slices.IndexFunc(m.codes, func(c AccessCode) bool { return c.ID == id })
}

func (m *MemStore) RevokeAccessCode(_ context.Context, id int64, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.codeIndex(id)
	if i < 0 {
		return ErrNotFound
	}
	if m.codes[i].RevokedAt.IsZero() {
		m.codes[i].RevokedAt = now
	}
	return nil
}

func (m *MemStore) TouchAccessCode(_ context.Context, id int64, now time.Time, ua string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := m.codeIndex(id); i >= 0 {
		m.codes[i].LastUsedAt, m.codes[i].LastUsedUA = now, ua
		m.codes[i].Uses++
	}
	return nil
}

func (m *MemStore) CreateCodeUser(_ context.Context, codeHash string, now time.Time, ua string, u User, c *Credential) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.codes, func(c AccessCode) bool { return c.CodeHash == codeHash })
	if i < 0 || m.codes[i].UserID != 0 || !m.codes[i].RevokedAt.IsZero() ||
		(!m.codes[i].ExpiresAt.IsZero() && !m.codes[i].ExpiresAt.After(now)) {
		return User{}, ErrAccessCodeInvalid
	}
	if c != nil {
		if m.credExists(c.CredentialID) {
			return User{}, ErrCredentialExists
		}
		u = m.insertUser(u, *c)
	} else {
		u = m.insertBareUser(u)
	}
	m.codes[i].UserID = u.ID
	m.codes[i].LastUsedAt, m.codes[i].LastUsedUA = now, ua
	m.codes[i].Uses++
	return u, nil
}

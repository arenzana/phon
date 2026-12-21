// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"phon/internal/auth"
)

// Auth returns the persistence the auth package needs, on this database.
func (s *Store) Auth() auth.Store { return authStore{s} }

type authStore struct{ s *Store }

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMS(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.UnixMilli(v)
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func (a authStore) HasUsers(ctx context.Context) (bool, error) {
	var n int
	err := a.s.db.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT 1 FROM users LIMIT 1)`).Scan(&n)
	return n > 0, err
}

func insertUserTx(ctx context.Context, tx *sql.Tx, u auth.User, c auth.Credential) (auth.User, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO users (id, name, handle, is_admin, created_at) VALUES (`+newUserID+`, ?, ?, ?, ?)`,
		u.Name, u.Handle, b2i(u.IsAdmin), ms(u.CreatedAt))
	if err != nil {
		return u, err
	}
	u.ID, _ = res.LastInsertId()
	_, err = tx.ExecContext(ctx, `INSERT INTO credentials (user_id, credential_id, name, data, created_at, last_used_at) VALUES (?, ?, ?, ?, ?, ?)`,
		u.ID, c.CredentialID, c.Name, c.Data, ms(c.CreatedAt), ms(c.LastUsedAt))
	if isUnique(err) {
		return u, auth.ErrCredentialExists
	}
	return u, err
}

func insertBareUserTx(ctx context.Context, tx *sql.Tx, u auth.User) (auth.User, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO users (id, name, handle, is_admin, created_at) VALUES (`+newUserID+`, ?, ?, 0, ?)`, u.Name, u.Handle, ms(u.CreatedAt))
	if err != nil {
		return u, err
	}
	u.ID, _ = res.LastInsertId()
	return u, nil
}

func (a authStore) CreateFirstUser(ctx context.Context, u auth.User, c auth.Credential) (auth.User, error) {
	err := a.s.tx(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return auth.ErrUsersExist
		}
		var err error
		u, err = insertUserTx(ctx, tx, u, c)
		return err
	})
	return u, err
}

func (a authStore) CreateInvitedUser(ctx context.Context, inviteHash string, now time.Time, u auth.User, c *auth.Credential) (auth.User, error) {
	err := a.s.tx(func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM invites WHERE code_hash = ? AND used_at = 0 AND used_by IS NULL AND expires_at > ?`,
			inviteHash, ms(now)).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.ErrInviteInvalid
		}
		if err != nil {
			return err
		}
		if c != nil {
			if u, err = insertUserTx(ctx, tx, u, *c); err != nil {
				return err
			}
		} else if u, err = insertBareUserTx(ctx, tx, u); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE invites SET used_by = ?, used_at = ? WHERE id = ?`, u.ID, ms(now), id)
		return err
	})
	return u, err
}

func scanAuthUser(row interface{ Scan(...any) error }) (auth.User, error) {
	var u auth.User
	var created int64
	err := row.Scan(&u.ID, &u.Name, &u.IsAdmin, &u.Handle, &created)
	u.CreatedAt = fromMS(created)
	return u, err
}

func (a authStore) UserByHandle(ctx context.Context, handle []byte) (auth.User, error) {
	u, err := scanAuthUser(a.s.db.QueryRowContext(ctx, `SELECT id, name, is_admin, handle, created_at FROM users WHERE handle = ?`, handle))
	if errors.Is(err, sql.ErrNoRows) {
		return u, auth.ErrNotFound
	}
	return u, err
}

func (a authStore) CredentialsByUser(ctx context.Context, userID int64) ([]auth.Credential, error) {
	rows, err := a.s.db.QueryContext(ctx, `SELECT id, user_id, credential_id, name, data, created_at, last_used_at FROM credentials WHERE user_id = ? ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []auth.Credential{}
	for rows.Next() {
		var c auth.Credential
		var created, used int64
		if err := rows.Scan(&c.ID, &c.UserID, &c.CredentialID, &c.Name, &c.Data, &created, &used); err != nil {
			return nil, err
		}
		c.CreatedAt, c.LastUsedAt = fromMS(created), fromMS(used)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (a authStore) AddCredential(ctx context.Context, c auth.Credential) (auth.Credential, error) {
	res, err := a.s.db.ExecContext(ctx, `INSERT INTO credentials (user_id, credential_id, name, data, created_at, last_used_at)
		SELECT id, ?, ?, ?, ?, ? FROM users WHERE id = ?`, c.CredentialID, c.Name, c.Data, ms(c.CreatedAt), ms(c.LastUsedAt), c.UserID)
	if isUnique(err) {
		return c, auth.ErrCredentialExists
	}
	if err != nil {
		return c, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return c, auth.ErrNotFound
	}
	c.ID, _ = res.LastInsertId()
	return c, nil
}

func (a authStore) affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return auth.ErrNotFound
	}
	return nil
}

func (a authStore) UpdateCredentialData(ctx context.Context, userID, id int64, data []byte, usedAt time.Time) error {
	return a.affected(a.s.db.ExecContext(ctx, `UPDATE credentials SET data = ?, last_used_at = ? WHERE id = ? AND user_id = ?`, data, ms(usedAt), id, userID))
}

func (a authStore) RenameCredential(ctx context.Context, userID, id int64, name string) error {
	return a.affected(a.s.db.ExecContext(ctx, `UPDATE credentials SET name = ? WHERE id = ? AND user_id = ?`, name, id, userID))
}

func (a authStore) DeleteCredential(ctx context.Context, userID, id int64) error {
	return a.s.tx(func(tx *sql.Tx) error {
		var mine, total int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE id = ?), count(*) FROM credentials WHERE user_id = ?`, id, userID).Scan(&mine, &total); err != nil {
			return err
		}
		if mine == 0 {
			return auth.ErrNotFound
		}
		if total <= 1 {
			return auth.ErrLastCredential
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM credentials WHERE id = ? AND user_id = ?`, id, userID)
		return err
	})
}

func (a authStore) CreateInvite(ctx context.Context, inv auth.Invite) (auth.Invite, error) {
	res, err := a.s.db.ExecContext(ctx, `INSERT INTO invites (code_hash, created_by, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		inv.CodeHash, inv.CreatedBy, ms(inv.CreatedAt), ms(inv.ExpiresAt))
	if err != nil {
		return inv, err
	}
	inv.ID, _ = res.LastInsertId()
	return inv, nil
}

func scanInvite(row interface{ Scan(...any) error }) (auth.Invite, error) {
	var inv auth.Invite
	var created, expires, usedAt int64
	var usedBy sql.NullInt64
	err := row.Scan(&inv.ID, &inv.CodeHash, &inv.CreatedBy, &created, &expires, &usedBy, &usedAt)
	inv.CreatedAt, inv.ExpiresAt, inv.UsedAt, inv.UsedBy = fromMS(created), fromMS(expires), fromMS(usedAt), usedBy.Int64
	return inv, err
}

const inviteCols = `id, code_hash, created_by, created_at, expires_at, used_by, used_at`

func (a authStore) InviteByHash(ctx context.Context, codeHash string) (auth.Invite, error) {
	inv, err := scanInvite(a.s.db.QueryRowContext(ctx, `SELECT `+inviteCols+` FROM invites WHERE code_hash = ?`, codeHash))
	if errors.Is(err, sql.ErrNoRows) {
		return inv, auth.ErrNotFound
	}
	return inv, err
}

func (a authStore) ListInvites(ctx context.Context) ([]auth.Invite, error) {
	rows, err := a.s.db.QueryContext(ctx, `SELECT `+inviteCols+` FROM invites ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []auth.Invite{}
	for rows.Next() {
		inv, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (a authStore) CreateSession(ctx context.Context, sess auth.Session) error {
	if sess.Kind == "" {
		sess.Kind = auth.KindBrowser
	}
	_, err := a.s.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at, kind, name, via, user_agent)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.TokenHash, sess.UserID, ms(sess.CreatedAt), ms(sess.LastSeenAt), ms(sess.ExpiresAt), sess.Kind, sess.Name, sess.Via, sess.UserAgent)
	return err
}

const sessionCols = `s.rowid, s.token_hash, s.user_id, s.created_at, s.last_seen_at, s.expires_at, s.kind, s.name, s.via, s.user_agent`

func scanSession(row interface{ Scan(...any) error }, extra ...any) (auth.Session, error) {
	var sess auth.Session
	var created, seen, expires int64
	err := row.Scan(append([]any{&sess.ID, &sess.TokenHash, &sess.UserID, &created, &seen, &expires, &sess.Kind, &sess.Name, &sess.Via, &sess.UserAgent}, extra...)...)
	sess.CreatedAt, sess.LastSeenAt, sess.ExpiresAt = fromMS(created), fromMS(seen), fromMS(expires)
	return sess, err
}

func (a authStore) UserSessions(ctx context.Context, userID int64) ([]auth.Session, error) {
	rows, err := a.s.db.QueryContext(ctx, `SELECT `+sessionCols+` FROM sessions s WHERE s.user_id = ? ORDER BY s.created_at DESC, s.rowid DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []auth.Session
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (a authStore) RenameUserSession(ctx context.Context, userID, id int64, name string) error {
	return a.affected(a.s.db.ExecContext(ctx, `UPDATE sessions SET name = ? WHERE rowid = ? AND user_id = ?`, name, id, userID))
}

func (a authStore) DeleteUserSession(ctx context.Context, userID, id int64) (string, error) {
	var hash string
	err := a.s.db.QueryRowContext(ctx, `DELETE FROM sessions WHERE rowid = ? AND user_id = ? RETURNING token_hash`, id, userID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", auth.ErrNotFound
	}
	return hash, err
}

func (a authStore) CreateDeviceCode(ctx context.Context, c auth.DeviceCode) (auth.DeviceCode, error) {
	var creator any
	if c.CreatedBy != 0 {
		creator = c.CreatedBy
	}
	err := a.s.tx(func(tx *sql.Tx) error {
		// Codes a day past their end or their use are no longer needed
		// (and code_hash is unique: old short codes would collide).
		day := ms(c.CreatedAt.Add(-24 * time.Hour))
		if _, err := tx.ExecContext(ctx, `DELETE FROM device_codes WHERE expires_at < ? OR (used_at > 0 AND used_at < ?)`, day, day); err != nil {
			return err
		}
		// One live Link a device code per account, in the same transaction
		// so two requests at once cannot leave two.
		if c.Kind == auth.KindLink {
			if _, err := tx.ExecContext(ctx, `UPDATE device_codes SET expires_at = ? WHERE user_id = ? AND kind = ? AND used_at = 0 AND expires_at > ?`,
				ms(c.CreatedAt), c.UserID, c.Kind, ms(c.CreatedAt)); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO device_codes (code_hash, kind, user_id, created_by, created_at, expires_at)
			SELECT ?, ?, id, ?, ?, ? FROM users WHERE id = ?`, c.CodeHash, c.Kind, creator, ms(c.CreatedAt), ms(c.ExpiresAt), c.UserID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return auth.ErrNotFound
		}
		c.ID, _ = res.LastInsertId()
		return nil
	})
	return c, err
}

func (a authStore) ExpireDeviceCodes(ctx context.Context, userID int64, kind string, now time.Time) error {
	_, err := a.s.db.ExecContext(ctx, `UPDATE device_codes SET expires_at = ? WHERE user_id = ? AND kind = ? AND used_at = 0 AND expires_at > ?`,
		ms(now), userID, kind, ms(now))
	return err
}

func (a authStore) ConsumeDeviceCode(ctx context.Context, codeHash string, now time.Time) (auth.DeviceCode, error) {
	var c auth.DeviceCode
	var creator sql.NullInt64
	var created, expires int64
	err := a.s.db.QueryRowContext(ctx, `UPDATE device_codes SET used_at = ? WHERE code_hash = ? AND used_at = 0 AND expires_at > ?
		RETURNING id, code_hash, kind, user_id, created_by, created_at, expires_at`, ms(now), codeHash, ms(now)).
		Scan(&c.ID, &c.CodeHash, &c.Kind, &c.UserID, &creator, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return c, auth.ErrAccessCodeInvalid
	}
	c.CreatedBy, c.CreatedAt, c.ExpiresAt, c.UsedAt = creator.Int64, fromMS(created), fromMS(expires), now
	return c, err
}

func (a authStore) SessionUser(ctx context.Context, tokenHash string) (auth.Session, auth.User, error) {
	var u auth.User
	var userCreated int64
	sess, err := scanSession(a.s.db.QueryRowContext(ctx, `SELECT `+sessionCols+`,
		u.id, u.name, u.is_admin, u.handle, u.created_at FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ?`, tokenHash),
		&u.ID, &u.Name, &u.IsAdmin, &u.Handle, &userCreated)
	if errors.Is(err, sql.ErrNoRows) {
		return sess, u, auth.ErrNotFound
	}
	u.CreatedAt = fromMS(userCreated)
	return sess, u, err
}

func (a authStore) TouchSession(ctx context.Context, tokenHash string, lastSeenAt, expiresAt time.Time) error {
	_, err := a.s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ?, expires_at = ? WHERE token_hash = ?`, ms(lastSeenAt), ms(expiresAt), tokenHash)
	return err
}

func (a authStore) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := a.s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (a authStore) DeleteExpiredSessions(ctx context.Context, now time.Time) (int, error) {
	res, err := a.s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, ms(now))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (a authStore) UserByID(ctx context.Context, id int64) (auth.User, error) {
	u, err := scanAuthUser(a.s.db.QueryRowContext(ctx, `SELECT id, name, is_admin, handle, created_at FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return u, auth.ErrNotFound
	}
	return u, err
}

const accessCodeCols = `c.id, c.code_hash, coalesce(c.user_id, 0), coalesce(u.name, c.account_name), c.label,
	coalesce(c.created_by, 0), c.created_at, c.expires_at, c.revoked_at, c.last_used_at, c.last_used_ua, c.uses
	FROM access_codes c LEFT JOIN users u ON u.id = c.user_id`

func scanAccessCode(row interface{ Scan(...any) error }) (auth.AccessCode, error) {
	var c auth.AccessCode
	var created, expires, revoked, used int64
	err := row.Scan(&c.ID, &c.CodeHash, &c.UserID, &c.AccountName, &c.Label, &c.CreatedBy,
		&created, &expires, &revoked, &used, &c.LastUsedUA, &c.Uses)
	c.CreatedAt, c.ExpiresAt, c.RevokedAt, c.LastUsedAt = fromMS(created), fromMS(expires), fromMS(revoked), fromMS(used)
	return c, err
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func (a authStore) CreateAccessCode(ctx context.Context, c auth.AccessCode) (auth.AccessCode, error) {
	err := a.s.tx(func(tx *sql.Tx) error {
		if c.UserID != 0 {
			var name string
			err := tx.QueryRowContext(ctx, `SELECT name FROM users WHERE id = ?`, c.UserID).Scan(&name)
			if errors.Is(err, sql.ErrNoRows) {
				return auth.ErrNotFound
			}
			if err != nil {
				return err
			}
			c.AccountName = name
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO access_codes (code_hash, user_id, account_name, label, created_by, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, c.CodeHash, nullID(c.UserID), c.AccountName, c.Label, nullID(c.CreatedBy), ms(c.CreatedAt), ms(c.ExpiresAt))
		if err != nil {
			return err
		}
		c.ID, _ = res.LastInsertId()
		return nil
	})
	return c, err
}

func (a authStore) AccessCodeByHash(ctx context.Context, codeHash string) (auth.AccessCode, error) {
	c, err := scanAccessCode(a.s.db.QueryRowContext(ctx, `SELECT `+accessCodeCols+` WHERE c.code_hash = ?`, codeHash))
	if errors.Is(err, sql.ErrNoRows) {
		return c, auth.ErrNotFound
	}
	return c, err
}

func (a authStore) ListAccessCodes(ctx context.Context) ([]auth.AccessCode, error) {
	rows, err := a.s.db.QueryContext(ctx, `SELECT `+accessCodeCols+` ORDER BY c.created_at DESC, c.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []auth.AccessCode{}
	for rows.Next() {
		c, err := scanAccessCode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (a authStore) RevokeAccessCode(ctx context.Context, id int64, now time.Time) error {
	return a.s.tx(func(tx *sql.Tx) error {
		if err := a.affected(tx.ExecContext(ctx, `UPDATE access_codes SET revoked_at = ? WHERE id = ? AND revoked_at = 0`, ms(now), id)); err == nil {
			return nil
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM access_codes WHERE id = ?`, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return auth.ErrNotFound
		}
		return nil // already revoked
	})
}

func (a authStore) TouchAccessCode(ctx context.Context, id int64, now time.Time, ua string) error {
	_, err := a.s.db.ExecContext(ctx, `UPDATE access_codes SET last_used_at = ?, last_used_ua = ?, uses = uses + 1 WHERE id = ?`, ms(now), ua, id)
	return err
}

func (a authStore) CreateCodeUser(ctx context.Context, codeHash string, now time.Time, ua string, u auth.User, c *auth.Credential) (auth.User, error) {
	err := a.s.tx(func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM access_codes WHERE code_hash = ? AND user_id IS NULL AND revoked_at = 0
			AND (expires_at = 0 OR expires_at > ?)`, codeHash, ms(now)).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.ErrAccessCodeInvalid
		}
		if err != nil {
			return err
		}
		if c != nil {
			if u, err = insertUserTx(ctx, tx, u, *c); err != nil {
				return err
			}
		} else if u, err = insertBareUserTx(ctx, tx, u); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE access_codes SET user_id = ?, last_used_at = ?, last_used_ua = ?, uses = uses + 1 WHERE id = ?`,
			u.ID, ms(now), ua, id)
		return err
	})
	return u, err
}

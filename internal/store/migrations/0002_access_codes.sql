-- Access codes: an admin-made, revocable way in for one account (App Review,
-- someone who cannot use a passkey). Only the SHA-256 of the code is stored.
-- user_id is NULL for a code that creates its account on first use (named by
-- account_name); the first use binds it.
CREATE TABLE access_codes (
  id           INTEGER PRIMARY KEY,
  code_hash    TEXT    NOT NULL UNIQUE,            -- sha256 of the code; the code itself is shown once
  user_id      INTEGER REFERENCES users(id) ON DELETE CASCADE,
  account_name TEXT    NOT NULL DEFAULT '',        -- name the account gets, while user_id is NULL
  label        TEXT    NOT NULL DEFAULT '',        -- admin's note: "App Review"
  created_by   INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at   INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL DEFAULT 0,         -- 0 = never
  revoked_at   INTEGER NOT NULL DEFAULT 0,
  last_used_at INTEGER NOT NULL DEFAULT 0,
  last_used_ua TEXT    NOT NULL DEFAULT '',
  uses         INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX access_codes_user ON access_codes(user_id);

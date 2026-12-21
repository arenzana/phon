-- Device keys (docs/api.md, "Devices"): a sign-in that never expires, made
-- by redeeming a code, listed and revocable under Settings > Devices. They
-- are sessions of kind 'device'; browser sign-ins are kind 'browser'.
ALTER TABLE sessions ADD COLUMN kind TEXT NOT NULL DEFAULT 'browser';
ALTER TABLE sessions ADD COLUMN name TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN via TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN user_agent TEXT NOT NULL DEFAULT '';

-- One-time codes for an existing account: "Link a device" (made by the
-- person, minutes long) and recovery codes (made by an admin).
CREATE TABLE device_codes (
  id         INTEGER PRIMARY KEY,
  code_hash  TEXT    NOT NULL UNIQUE,              -- sha256 of the normalised code
  kind       TEXT    NOT NULL,                     -- link | recovery
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX device_codes_user ON device_codes(user_id);

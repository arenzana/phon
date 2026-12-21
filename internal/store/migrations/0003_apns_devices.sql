-- Native app devices for Apple Push Notification service (native app request 3-4).
CREATE TABLE apns_devices (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  token_key    TEXT    NOT NULL UNIQUE,            -- sha256 of the device token
  token_enc    BLOB    NOT NULL,                   -- the token, sealed: a capability to notify the device
  environment  TEXT    NOT NULL,                   -- sandbox | production
  bundle_id    TEXT    NOT NULL DEFAULT '',
  device       TEXT    NOT NULL DEFAULT '',        -- "Ana's iPhone": shown in Settings
  platform     TEXT    NOT NULL DEFAULT 'ios',     -- ios | macos
  created_at   INTEGER NOT NULL,
  last_ok_at   INTEGER NOT NULL DEFAULT 0,
  fail_count   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX apns_devices_user ON apns_devices(user_id);

-- design notes "Wake words and bleeping": swear words counted in the episode's
-- transcript (NULL until there is one), for "Swearing · N times".
ALTER TABLE episodes ADD COLUMN profanity_count INTEGER;

-- Desert Ant counts one licence per distinct end-user device the server
-- serves in a month. Days each client device was used, to pick a user's
-- stable primary device for background work (seeded from last_seen).
CREATE TABLE client_device_days (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  device  TEXT    NOT NULL,
  day     TEXT    NOT NULL, -- YYYY-MM-DD, UTC
  PRIMARY KEY (user_id, device, day)
);
INSERT OR IGNORE INTO client_device_days (user_id, device, day)
  SELECT user_id, device, date(last_seen / 1000, 'unixepoch') FROM client_devices;

-- Every call to Voz/Who on the server and the device ID it carried.
CREATE TABLE voz_calls (
  id         INTEGER PRIMARY KEY,
  at         INTEGER NOT NULL,
  episode_id INTEGER NOT NULL,
  kind       TEXT    NOT NULL, -- transcribe | diarize | spotcheck
  engine     TEXT    NOT NULL,
  device     TEXT    NOT NULL,
  why        TEXT    NOT NULL  -- played | queued | primary | none
);
CREATE INDEX voz_calls_at ON voz_calls(at);

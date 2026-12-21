-- docs/ARCHITECTURE.md: native clients apply audio effects themselves and
-- download the original plus its analysis; the server renders only for
-- clients that ask (the web app).

-- How a client applies audio settings: 'device' when it sends
-- Wilco-Effects: device (the native app), else the server renders for it.
ALTER TABLE client_devices ADD COLUMN effects TEXT NOT NULL DEFAULT '';

-- One analysis per episode copy: loudness and the silence map on the
-- original's timeline. asset_sha256 ties it to the copy it measured.
CREATE TABLE episode_analysis (
  episode_id   INTEGER PRIMARY KEY REFERENCES episodes(id) ON DELETE CASCADE,
  version      INTEGER NOT NULL,
  asset_sha256 TEXT    NOT NULL,
  duration     REAL    NOT NULL,
  data         TEXT    NOT NULL,
  created_at   INTEGER NOT NULL
);

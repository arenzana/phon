-- Edge AI (design notes "Edge AI"): Apple devices transcribe episodes and upload.

-- What each native install can run, re-sent on every launch.
CREATE TABLE edge_devices (
  device           TEXT    PRIMARY KEY,          -- the install's UUID
  user_id          INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  class            TEXT    NOT NULL DEFAULT '',  -- iphone | ipad | mac
  model            TEXT    NOT NULL DEFAULT '',
  os               TEXT    NOT NULL DEFAULT '',
  app_build        INTEGER NOT NULL DEFAULT 0,
  charging_only    INTEGER NOT NULL DEFAULT 1,
  apple_intelligence INTEGER NOT NULL DEFAULT 0,
  use_for_analysis INTEGER NOT NULL DEFAULT 1,   -- the device's own switch
  engines          TEXT    NOT NULL DEFAULT '[]',-- [{job, engine, version, languages, x_realtime, context}]
  last_seen        INTEGER NOT NULL
);
CREATE INDEX edge_devices_user ON edge_devices(user_id);

-- One job per episode and kind, offered to devices until it is done or the
-- deadline passes (then the server does it itself).
CREATE TABLE edge_jobs (
  id            INTEGER PRIMARY KEY,
  episode_id    INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  kind          TEXT    NOT NULL DEFAULT 'transcript',
  status        TEXT    NOT NULL DEFAULT 'open',  -- open | done | fallback
  audio_etag    TEXT    NOT NULL,                 -- the server copy the job is for
  language      TEXT    NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  deadline_at   INTEGER NOT NULL,
  lease         TEXT    NOT NULL DEFAULT '',
  lease_device  TEXT    NOT NULL DEFAULT '',
  lease_expires INTEGER NOT NULL DEFAULT 0,
  engine        TEXT    NOT NULL DEFAULT '',      -- of the accepted result
  version       TEXT    NOT NULL DEFAULT '',
  device_class  TEXT    NOT NULL DEFAULT '',
  wall_seconds  REAL    NOT NULL DEFAULT 0,
  audio_seconds REAL    NOT NULL DEFAULT 0,
  done_at       INTEGER NOT NULL DEFAULT 0,
  reason        TEXT    NOT NULL DEFAULT ''       -- why a result was rejected, or why the server took over
);
CREATE UNIQUE INDEX edge_jobs_open ON edge_jobs(episode_id, kind) WHERE status = 'open';
CREATE INDEX edge_jobs_status ON edge_jobs(status, deadline_at);

-- Which (job, engine, version prefix) results are accepted. The admin can
-- change it; spot checks suspend a version that drifts.
CREATE TABLE edge_engines (
  kind      TEXT    NOT NULL,
  engine    TEXT    NOT NULL,
  version   TEXT    NOT NULL,                  -- a prefix: "0.7" accepts 0.7.0, 0.7.1, ...
  status    TEXT    NOT NULL DEFAULT 'accepted', -- accepted | suspended | off
  checks    INTEGER NOT NULL DEFAULT 0,        -- spot checks run
  fails     INTEGER NOT NULL DEFAULT 0,        -- consecutive failed spot checks
  accepted  INTEGER NOT NULL DEFAULT 0,        -- results accepted
  note      TEXT    NOT NULL DEFAULT '',
  PRIMARY KEY (kind, engine, version)
);
-- On-device tests: Voz 0.7 + feed vocabulary passes (11.1% names, 11.1% WER);
-- Apple SpeechTranscriber fails on names (25.9%), so it starts off.
INSERT INTO edge_engines (kind, engine, version, status, note) VALUES
  ('transcript', 'voz', '0.7', 'accepted', 'ON-DEVICE.md: 11.1% name errors, 11.1% WER'),
  ('transcript', 'apple-speech', '27', 'off', 'ON-DEVICE.md: fails on names (25.9%)');

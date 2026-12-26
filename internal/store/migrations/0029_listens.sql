-- Listening history (docs/api.md, "Listening history and stats"). The players
-- record spans of continuous playback and send them with POST /api/listens.
-- listen_spans keeps the raw spans for 400 days (PruneGrowth); listen_days
-- (per local day and show) and listen_episodes (per episode) are summaries
-- updated as each span is stored and kept until the user deletes their
-- history or account. Stats read only the summaries.
CREATE TABLE listen_spans (
  user_id          INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  id               TEXT    NOT NULL,          -- made on the device
  episode_id       INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  show_id          INTEGER NOT NULL,
  started_at       INTEGER NOT NULL,          -- ms, device clock
  ended_at         INTEGER NOT NULL,
  tz_offset_min    INTEGER NOT NULL DEFAULT 0,
  day              TEXT    NOT NULL,          -- local date of started_at
  from_s           REAL    NOT NULL DEFAULT 0,
  to_s             REAL    NOT NULL DEFAULT 0,
  listened_s       REAL    NOT NULL,
  speed            REAL    NOT NULL DEFAULT 1,
  saved_silence_s  REAL    NOT NULL DEFAULT 0,
  saved_skips_s    REAL    NOT NULL DEFAULT 0,
  skipped_chapters INTEGER NOT NULL DEFAULT 0,
  client           TEXT    NOT NULL DEFAULT 'other',
  output           TEXT    NOT NULL DEFAULT '',
  finished         INTEGER NOT NULL DEFAULT 0,
  created_at       INTEGER NOT NULL,
  PRIMARY KEY (user_id, id)
);
CREATE INDEX listen_spans_ended ON listen_spans (ended_at);
CREATE INDEX listen_spans_episode ON listen_spans (episode_id);

CREATE TABLE listen_days (
  user_id          INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  day              TEXT    NOT NULL,          -- local YYYY-MM-DD
  show_id          INTEGER NOT NULL,
  listened_s       REAL    NOT NULL DEFAULT 0,
  speed_s          REAL    NOT NULL DEFAULT 0, -- sum of listened_s * speed, for the average speed
  saved_speed_s    REAL    NOT NULL DEFAULT 0, -- wall-clock seconds saved
  saved_silence_s  REAL    NOT NULL DEFAULT 0,
  saved_skips_s    REAL    NOT NULL DEFAULT 0,
  skipped_chapters INTEGER NOT NULL DEFAULT 0,
  spans            INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (user_id, day, show_id)
);

CREATE TABLE listen_episodes (
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  episode_id   INTEGER NOT NULL,
  show_id      INTEGER NOT NULL,
  first_day    TEXT    NOT NULL,
  last_day     TEXT    NOT NULL,
  listened_s   REAL    NOT NULL DEFAULT 0,
  finished_day TEXT    NOT NULL DEFAULT '', -- the day it was first finished
  PRIMARY KEY (user_id, episode_id)
);
CREATE INDEX listen_episodes_finished ON listen_episodes (user_id, finished_day);

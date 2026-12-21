-- Share links (app.phon.fm/s/{id}): what was shared, never who shared it.
CREATE TABLE shares (
  id         TEXT    PRIMARY KEY,                  -- 8 random base62 characters
  kind       TEXT    NOT NULL,                     -- episode | moment | show | clip | quote
  show_id    INTEGER NOT NULL REFERENCES shows(id) ON DELETE CASCADE,
  episode_id INTEGER REFERENCES episodes(id) ON DELETE CASCADE,
  start      REAL    NOT NULL DEFAULT 0,           -- seconds: the moment, or the clip or quote's start
  end        REAL    NOT NULL DEFAULT 0,
  quote      TEXT    NOT NULL DEFAULT '',          -- the passage the person chose (quote cards only)
  speaker    TEXT    NOT NULL DEFAULT '',          -- the quote's speaker, when the transcript names one
  theme      TEXT    NOT NULL DEFAULT 'light',     -- light | dark
  created_at INTEGER NOT NULL,
  revoked_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX shares_episode ON shares(episode_id);

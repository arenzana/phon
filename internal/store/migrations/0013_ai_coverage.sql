-- Who pays for AI (design notes "Who pays for AI: your own key on your device").
-- The server's Anthropic key pays only for episodes of shows a covered user
-- follows (admins are always covered). Results a device made with a user's
-- own key are shared only when that user is trusted; otherwise they belong
-- to that user (owner_id).
ALTER TABLE users ADD COLUMN ai_covered INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN ai_trusted INTEGER NOT NULL DEFAULT 0;

-- 0 = shared with everyone; otherwise the only user who sees the chapter.
ALTER TABLE chapters ADD COLUMN owner_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX chapters_owner ON chapters(episode_id, owner_id);

-- Speaker names from an untrusted user's own key: theirs only.
CREATE TABLE user_auto_speakers (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  episode_id INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  speakers   TEXT    NOT NULL DEFAULT '{}',
  PRIMARY KEY (user_id, episode_id)
);

-- Every AI result a device uploaded: who paid, with which spec.
CREATE TABLE ai_device_results (
  id           INTEGER PRIMARY KEY,
  at           INTEGER NOT NULL,
  user_id      INTEGER NOT NULL,
  episode_id   INTEGER NOT NULL,
  role         TEXT    NOT NULL,
  spec_version INTEGER NOT NULL,
  model        TEXT    NOT NULL DEFAULT '',
  tokens_in    INTEGER NOT NULL DEFAULT 0,
  tokens_out   INTEGER NOT NULL DEFAULT 0,
  shared       INTEGER NOT NULL DEFAULT 0,
  summary      TEXT    NOT NULL DEFAULT ''
);

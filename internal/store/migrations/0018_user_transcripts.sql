-- A transcript made on the device of a user who is not the admin, covered
-- or trusted applies to that user only (the same rule as
-- device AI results). It lives apart from the shared transcripts table, so
-- nothing that reads shared transcripts (paid AI, renders, word spans,
-- profanity counts) can pick it up. A shared transcript, when there is one,
-- wins for everyone.
CREATE TABLE user_transcripts (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  episode_id INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  engine     TEXT    NOT NULL DEFAULT '',
  language   TEXT    NOT NULL DEFAULT '',
  timed      INTEGER NOT NULL DEFAULT 0,
  segments   TEXT    NOT NULL,                     -- JSON [{start, end, speaker_id?, text, words?}]
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, episode_id)
);
CREATE INDEX user_transcripts_episode ON user_transcripts(episode_id);

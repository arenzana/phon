-- Voice matching. episode_voices holds one voice summary (a speaker
-- embedding from Parakeet's CAM++ model, a unit vector of float32, little
-- endian) per labelled speaker of our own transcript of an episode. They are
-- made from the episode's public audio, replaced when the speaker labels
-- change, and never returned by the API.
CREATE TABLE episode_voices (
  episode_id INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  speaker    TEXT    NOT NULL,          -- s1, s2... as in the transcript
  model      TEXT    NOT NULL,          -- campplus-en-voxceleb
  embedding  BLOB    NOT NULL,
  seconds    REAL    NOT NULL,          -- speech the summary was made from
  created_at INTEGER NOT NULL,
  PRIMARY KEY (episode_id, speaker)
);

-- A listener's learnt voices: when someone names a speaker, that speaker's
-- voice is kept under the name, for them and that show only, and speakers of
-- the show's other episodes who sound the same get the name ("by voice").
-- sources lists the [episode_id, speaker] pairs it was learnt from; the
-- embedding is their average. Deleted with the account, or when the listener
-- forgets the voice.
CREATE TABLE voices (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  show_id    INTEGER NOT NULL REFERENCES shows(id) ON DELETE CASCADE,
  name       TEXT    NOT NULL,
  model      TEXT    NOT NULL DEFAULT '',
  embedding  BLOB,                       -- NULL until a source has a voice summary
  sources    TEXT    NOT NULL DEFAULT '[]',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE (user_id, show_id, name)
);

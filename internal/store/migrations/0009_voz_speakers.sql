-- Voz on the server needs the end-user device each transcription serves
-- (Desert Ant server licence), and Who adds speaker labels.

-- Devices a user's clients identify themselves as (Wilco-Device header:
-- the web app's random id, the native app's install id).
CREATE TABLE client_devices (
  user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  device    TEXT    NOT NULL,
  last_seen INTEGER NOT NULL,
  PRIMARY KEY (user_id, device)
);

-- Auto names for a transcript's speakers: {"s1": {"name": "...", "by": "intro"}}.
ALTER TABLE transcripts ADD COLUMN speakers TEXT NOT NULL DEFAULT '{}';

-- A user's names and merges for speakers, set from a show's transcripts
-- (PUT /api/shows/{id}/speakers). Who's speaker ids hold within one episode
-- only, so a name is kept per episode; names a user gave on a show are also
-- matched in its other episodes when a speaker says one ("I'm Casey").
CREATE TABLE speaker_names (
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  show_id     INTEGER NOT NULL REFERENCES shows(id) ON DELETE CASCADE,
  episode_id  INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  speaker     TEXT    NOT NULL,
  name        TEXT    NOT NULL DEFAULT '',
  merged_into TEXT    NOT NULL DEFAULT '',
  PRIMARY KEY (user_id, episode_id, speaker)
);
CREATE INDEX speaker_names_show ON speaker_names(user_id, show_id);

-- The language spoken in the episode, as Desert Ant Ear heard it (server or
-- device). The feed's language is only a hint. '' until known.
ALTER TABLE episodes ADD COLUMN spoken_language TEXT NOT NULL DEFAULT '';

-- Name fixes from the chapters call (heard -> correct, only feed terms):
-- the fixes applied, and the segments as recognised so they can be undone
-- ('' when nothing was fixed).
ALTER TABLE transcripts ADD COLUMN fixes TEXT NOT NULL DEFAULT '[]';
ALTER TABLE transcripts ADD COLUMN original_segments TEXT NOT NULL DEFAULT '';

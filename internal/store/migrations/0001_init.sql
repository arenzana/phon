-- Phon schema. Times are Unix milliseconds. Durations and positions are seconds (REAL).
-- URLs that the server fetches (feeds, enclosures) are stored encrypted (AES-256-GCM,
-- *_enc columns): private feeds carry member tokens in them.

CREATE TABLE users (
  id          INTEGER PRIMARY KEY,
  name        TEXT    NOT NULL,                    -- display name, not unique
  handle      BLOB    NOT NULL UNIQUE,             -- WebAuthn user handle: random, never changes
  is_admin    INTEGER NOT NULL DEFAULT 0,          -- role: 0 = normal, 1 = admin
  theme       TEXT    NOT NULL DEFAULT 'system',   -- paper | snow | night | slate | system
  accent      TEXT    NOT NULL DEFAULT '',         -- '#rrggbb', '' = app default
  icon        TEXT    NOT NULL DEFAULT 'dark',     -- app icon: dark | light
  settings    TEXT    NOT NULL DEFAULT '{}',       -- JSON: default audio settings, speed, skip intervals, ...
  seq         INTEGER NOT NULL DEFAULT 0,          -- change counter for device sync
  storage_limit INTEGER NOT NULL DEFAULT -1,       -- bytes of audio; -1 = the server's per-user default, 0 = none
  ai_limit_micros INTEGER NOT NULL DEFAULT -1,     -- monthly AI spend; -1 = the server's per-user default, 0 = none
  created_at  INTEGER NOT NULL
);

CREATE TABLE credentials (
  id            INTEGER PRIMARY KEY,
  user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  credential_id BLOB    NOT NULL UNIQUE,           -- WebAuthn credential id
  name          TEXT    NOT NULL DEFAULT '',
  data          BLOB    NOT NULL,                  -- the WebAuthn credential record, JSON
  created_at    INTEGER NOT NULL,
  last_used_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX credentials_user ON credentials(user_id);

CREATE TABLE invites (
  id          INTEGER PRIMARY KEY,
  code_hash   TEXT    NOT NULL UNIQUE,             -- sha256 of the code; the code itself is shown once
  created_by  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at  INTEGER NOT NULL,
  expires_at  INTEGER NOT NULL,
  used_by     INTEGER REFERENCES users(id) ON DELETE SET NULL,
  used_at     INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE sessions (
  token_hash   TEXT    PRIMARY KEY,                -- sha256 of the cookie value
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at   INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_id);

-- Web Push endpoints, one per browser or installed app. The endpoint is a
-- capability URL, so it is stored encrypted and matched by its hash.
CREATE TABLE push_subscriptions (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  endpoint_key TEXT    NOT NULL UNIQUE,            -- sha256 of the endpoint
  endpoint_enc BLOB    NOT NULL,
  p256dh       TEXT    NOT NULL,
  auth         TEXT    NOT NULL,
  device       TEXT    NOT NULL DEFAULT '',        -- "iPhone", "Chrome on Mac": shown in Settings
  created_at   INTEGER NOT NULL,
  last_ok_at   INTEGER NOT NULL DEFAULT 0,
  fail_count   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX push_subscriptions_user ON push_subscriptions(user_id);

-- AI providers. owner 0 is the server-wide default set by an admin; a row
-- with a user's id overrides it for that user. Keys are encrypted.
CREATE TABLE ai_keys (
  owner      INTEGER NOT NULL,                     -- 0 = server, otherwise users.id
  provider   TEXT    NOT NULL,                     -- anthropic | fireworks | ollama | openai | typesafe
  base_url   TEXT    NOT NULL DEFAULT '',          -- for ollama and OpenAI-compatible endpoints
  key_enc    BLOB,
  key_last4  TEXT    NOT NULL DEFAULT '',          -- the only part of a key ever shown again
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (owner, provider)
);

-- Which provider and model fills each AI role. Resolved user first, then server.
-- Roles: transcribe (only when the feed has no transcript), chapters (chapters
-- and summaries), sponsors (ads and sponsor reads), search (embeddings).
CREATE TABLE ai_models (
  owner      INTEGER NOT NULL,                     -- 0 = server, otherwise users.id
  role       TEXT    NOT NULL,
  provider   TEXT    NOT NULL,
  model      TEXT    NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (owner, role)
);

-- Comparison runs: a candidate model scored on the fixed episode sample,
-- by agreement with the reference model (text roles) or by word error rate
-- against publisher transcripts (transcribe). Higher score is better, 0..1.
CREATE TABLE ai_evals (
  id          INTEGER PRIMARY KEY,
  role        TEXT    NOT NULL,
  provider    TEXT    NOT NULL,
  model       TEXT    NOT NULL,
  reference   TEXT    NOT NULL DEFAULT '',         -- reference model, '' for transcribe
  metric      TEXT    NOT NULL,                    -- agreement | wer
  score       REAL    NOT NULL,
  samples     INTEGER NOT NULL DEFAULT 0,
  cost_micros INTEGER NOT NULL DEFAULT 0,          -- what the run cost, millionths of a US dollar
  detail      TEXT    NOT NULL DEFAULT '{}',       -- JSON: per-sample results
  created_at  INTEGER NOT NULL
);
CREATE INDEX ai_evals_role ON ai_evals(role, created_at DESC);

-- AI spend, one row per month, user, provider and role. user_id 0 is the
-- server itself (work shared by everyone). own_key rows are the user's own
-- bill and do not count against the limits.
CREATE TABLE ai_usage (
  month       TEXT    NOT NULL,                    -- 'YYYY-MM', UTC
  user_id     INTEGER NOT NULL,
  provider    TEXT    NOT NULL,
  role        TEXT    NOT NULL,
  own_key     INTEGER NOT NULL DEFAULT 0,
  calls       INTEGER NOT NULL DEFAULT 0,
  units       INTEGER NOT NULL DEFAULT 0,          -- tokens, or audio seconds for transcribe
  cost_micros INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (month, user_id, provider, role, own_key)
);

-- One row per feed, shared by every user subscribed to it.
CREATE TABLE shows (
  id              INTEGER PRIMARY KEY,
  feed_key        TEXT    NOT NULL UNIQUE,         -- sha256 of the normalised feed URL
  feed_url_enc    BLOB    NOT NULL,
  feed_host       TEXT    NOT NULL DEFAULT '',     -- for logs and display; never the full URL
  private         INTEGER NOT NULL DEFAULT 0,      -- URL carries a token: never shown to non-subscribers
  title           TEXT    NOT NULL DEFAULT '',
  author          TEXT    NOT NULL DEFAULT '',
  description     TEXT    NOT NULL DEFAULT '',
  link            TEXT    NOT NULL DEFAULT '',
  image_url       TEXT    NOT NULL DEFAULT '',
  language        TEXT    NOT NULL DEFAULT '',
  podcast_guid    TEXT    NOT NULL DEFAULT '',
  medium          TEXT    NOT NULL DEFAULT '',
  uses_podping    INTEGER NOT NULL DEFAULT 0,
  podping_key     TEXT    NOT NULL DEFAULT '',     -- normalised URL hash used to match Podping announcements
  meta            TEXT    NOT NULL DEFAULT '{}',   -- JSON: the rest of the parsed channel (Podcasting 2.0 tags, categories, ...)
  palette         TEXT    NOT NULL DEFAULT '',     -- JSON {background, ink, accent, dark}; '' = not extracted yet
  etag            TEXT    NOT NULL DEFAULT '',
  last_modified   TEXT    NOT NULL DEFAULT '',
  content_hash    TEXT    NOT NULL DEFAULT '',
  last_fetch_at   INTEGER NOT NULL DEFAULT 0,
  last_ok_at      INTEGER NOT NULL DEFAULT 0,
  last_episode_at INTEGER NOT NULL DEFAULT 0,
  fail_count      INTEGER NOT NULL DEFAULT 0,
  last_error      TEXT    NOT NULL DEFAULT '',
  next_fetch_at   INTEGER NOT NULL DEFAULT 0,
  created_at      INTEGER NOT NULL
);
CREATE INDEX shows_due ON shows(next_fetch_at);
CREATE INDEX shows_podping ON shows(podping_key) WHERE podping_key != '';

CREATE TABLE episodes (
  id               INTEGER PRIMARY KEY,
  show_id          INTEGER NOT NULL REFERENCES shows(id) ON DELETE CASCADE,
  guid             TEXT    NOT NULL,
  title            TEXT    NOT NULL DEFAULT '',
  description      TEXT    NOT NULL DEFAULT '',    -- show notes, HTML
  link             TEXT    NOT NULL DEFAULT '',
  published_at     INTEGER NOT NULL DEFAULT 0,
  duration         REAL    NOT NULL DEFAULT 0,
  enclosure_url_enc BLOB,
  enclosure_type   TEXT    NOT NULL DEFAULT '',
  enclosure_length INTEGER NOT NULL DEFAULT 0,
  image_url        TEXT    NOT NULL DEFAULT '',
  season           INTEGER NOT NULL DEFAULT 0,
  number           INTEGER NOT NULL DEFAULT 0,
  kind             TEXT    NOT NULL DEFAULT 'full', -- full | trailer | bonus | live
  meta             TEXT    NOT NULL DEFAULT '{}',   -- JSON: the rest of the parsed item (transcript refs, persons, soundbites, ...)
  palette          TEXT    NOT NULL DEFAULT '',     -- '' = use the show's
  first_seen_at    INTEGER NOT NULL,
  updated_at       INTEGER NOT NULL,
  gone             INTEGER NOT NULL DEFAULT 0,      -- no longer in the feed
  UNIQUE (show_id, guid)
);
CREATE INDEX episodes_show_date ON episodes(show_id, published_at DESC);

-- podcast:person entries, indexed so that tapping a person can list their
-- episodes across the shows a user follows. The full entries stay in meta.
CREATE TABLE episode_people (
  episode_id INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  show_id    INTEGER NOT NULL REFERENCES shows(id) ON DELETE CASCADE,
  name_key   TEXT    NOT NULL,                     -- lower-cased, space-folded name
  name       TEXT    NOT NULL,
  role       TEXT    NOT NULL DEFAULT 'host',
  image_url  TEXT    NOT NULL DEFAULT '',
  href       TEXT    NOT NULL DEFAULT '',
  PRIMARY KEY (episode_id, name_key, role)
);
CREATE INDEX episode_people_name ON episode_people(name_key, show_id);

CREATE TABLE subscriptions (
  user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  show_id        INTEGER NOT NULL REFERENCES shows(id) ON DELETE CASCADE,
  sends_to_queue INTEGER NOT NULL DEFAULT 0,       -- new episodes skip the Inbox
  remember_skips INTEGER NOT NULL DEFAULT 1,       -- chapter ticks become per-show rules
  seed           INTEGER NOT NULL DEFAULT 0,       -- put the newest episode in the Inbox at the first fetch
  notify         INTEGER NOT NULL DEFAULT 1,
  audio          TEXT    NOT NULL DEFAULT '',      -- JSON audio settings for this show; '' = user default
  tags           TEXT    NOT NULL DEFAULT '[]',    -- JSON array of user tags ("Comedy")
  created_at     INTEGER NOT NULL,
  seq            INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (user_id, show_id)
);
CREATE INDEX subscriptions_show ON subscriptions(show_id);

-- A user's relationship with an episode. No row means "in the library, untouched".
CREATE TABLE user_episodes (
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  episode_id   INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  state        TEXT    NOT NULL DEFAULT 'none',    -- none | inbox | queued | snoozed | dismissed | played
  snooze_until INTEGER NOT NULL DEFAULT 0,
  queue_pos    REAL    NOT NULL DEFAULT 0,         -- order within the Queue (fractional, so moves touch one row)
  position     REAL    NOT NULL DEFAULT 0,         -- seconds, source timeline
  position_at  INTEGER NOT NULL DEFAULT 0,         -- when position was recorded on the device
  played_at    INTEGER NOT NULL DEFAULT 0,
  state_at     INTEGER NOT NULL DEFAULT 0,
  seq          INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (user_id, episode_id)
);
CREATE INDEX user_episodes_state ON user_episodes(user_id, state);
CREATE INDEX user_episodes_seq ON user_episodes(user_id, seq);
CREATE INDEX user_episodes_snooze ON user_episodes(snooze_until) WHERE state = 'snoozed';

-- Chapters, on the source timeline. Ads, sponsor reads and jingles are chapters too.
CREATE TABLE chapters (
  id             INTEGER PRIMARY KEY,
  episode_id     INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  source         TEXT    NOT NULL,                 -- feed | id3 | notes | generated | detected
  kind           TEXT    NOT NULL DEFAULT 'content', -- content | intro | outro | jingle | ad | sponsor
  title          TEXT    NOT NULL DEFAULT '',
  start          REAL    NOT NULL,
  "end"          REAL    NOT NULL DEFAULT 0,       -- 0 = until the next chapter
  url            TEXT    NOT NULL DEFAULT '',
  image_url      TEXT    NOT NULL DEFAULT '',
  fingerprint_id INTEGER REFERENCES fingerprints(id) ON DELETE SET NULL,
  confidence     REAL    NOT NULL DEFAULT 1,
  created_at     INTEGER NOT NULL
);
CREATE INDEX chapters_episode ON chapters(episode_id, start);

-- Audio that recurs across a show's episodes (intro and outro jingles, stingers, repeated ads).
CREATE TABLE fingerprints (
  id         INTEGER PRIMARY KEY,
  show_id    INTEGER NOT NULL REFERENCES shows(id) ON DELETE CASCADE,
  kind       TEXT    NOT NULL,                     -- intro | outro | jingle | ad
  label      TEXT    NOT NULL DEFAULT '',
  duration   REAL    NOT NULL DEFAULT 0,
  data       BLOB    NOT NULL,
  seen       INTEGER NOT NULL DEFAULT 1,           -- episodes it has been found in
  created_at INTEGER NOT NULL
);
CREATE INDEX fingerprints_show ON fingerprints(show_id);

-- A user's remembered skip choice for a show. The most specific matcher wins:
-- fingerprint, then title, then kind.
CREATE TABLE skip_rules (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  show_id    INTEGER NOT NULL REFERENCES shows(id) ON DELETE CASCADE,
  matcher    TEXT    NOT NULL,                     -- kind | fingerprint | title
  value      TEXT    NOT NULL,                     -- 'ad' | fingerprint id | normalised chapter title
  action     TEXT    NOT NULL,                     -- skip | keep
  updated_at INTEGER NOT NULL,
  seq        INTEGER NOT NULL DEFAULT 0,
  UNIQUE (user_id, show_id, matcher, value)
);

-- A tick or untick on one chapter of one episode. Overrides the rules.
CREATE TABLE chapter_choices (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  chapter_id INTEGER NOT NULL REFERENCES chapters(id) ON DELETE CASCADE,
  action     TEXT    NOT NULL,                     -- skip | keep
  updated_at INTEGER NOT NULL,
  seq        INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (user_id, chapter_id)
);

CREATE TABLE transcripts (
  id         INTEGER PRIMARY KEY,
  episode_id INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  source     TEXT    NOT NULL,                     -- feed | stt
  engine     TEXT    NOT NULL DEFAULT '',
  language   TEXT    NOT NULL DEFAULT '',
  timed      INTEGER NOT NULL DEFAULT 0,           -- some segment carries a time: usable for seeking and skipping
  segments   TEXT    NOT NULL,                     -- JSON [{start, end, speaker, text, words?}]
  created_at INTEGER NOT NULL,
  UNIQUE (episode_id, source)                      -- one transcript per episode and source
);
CREATE INDEX transcripts_episode ON transcripts(episode_id);

-- The one copy of an episode's audio the server downloaded. Every user hears this copy.
CREATE TABLE assets (
  episode_id   INTEGER PRIMARY KEY REFERENCES episodes(id) ON DELETE CASCADE,
  path         TEXT    NOT NULL,
  bytes        INTEGER NOT NULL,
  sha256       TEXT    NOT NULL,
  content_type TEXT    NOT NULL DEFAULT '',
  duration     REAL    NOT NULL DEFAULT 0,
  analysis     TEXT    NOT NULL DEFAULT '',        -- JSON: hum, rumble, noise floor
  fetched_at   INTEGER NOT NULL,
  last_used_at INTEGER NOT NULL
);

-- Processed audio. stage 'clean' is the shared intermediate, 'final' is what a phone plays.
CREATE TABLE renditions (
  id           INTEGER PRIMARY KEY,
  episode_id   INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  stage        TEXT    NOT NULL,                   -- clean | final
  key          TEXT    NOT NULL,                   -- hash of the settings this stage depends on
  settings     TEXT    NOT NULL,                   -- JSON
  status       TEXT    NOT NULL DEFAULT 'pending', -- pending | running | ready | failed
  path         TEXT    NOT NULL DEFAULT '',
  bytes        INTEGER NOT NULL DEFAULT 0,
  content_type TEXT    NOT NULL DEFAULT '',
  duration     REAL    NOT NULL DEFAULT 0,
  timeline     TEXT    NOT NULL DEFAULT '',        -- JSON kept source ranges; '' = identical timeline
  loudness     TEXT    NOT NULL DEFAULT '',        -- JSON measurement from the clean stage
  error        TEXT    NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER NOT NULL,
  UNIQUE (episode_id, stage, key)
);

CREATE TABLE jobs (
  id          INTEGER PRIMARY KEY,
  kind        TEXT    NOT NULL,
  payload     TEXT    NOT NULL DEFAULT '{}',
  dedupe      TEXT,                                -- at most one unfinished job per value
  priority    INTEGER NOT NULL DEFAULT 0,          -- higher runs first
  status      TEXT    NOT NULL DEFAULT 'queued',   -- queued | running | done | failed
  attempts    INTEGER NOT NULL DEFAULT 0,
  max_attempts INTEGER NOT NULL DEFAULT 5,
  run_after   INTEGER NOT NULL DEFAULT 0,
  locked_at   INTEGER NOT NULL DEFAULT 0,
  last_error  TEXT    NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL,
  finished_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX jobs_ready ON jobs(status, priority DESC, run_after, id);
CREATE UNIQUE INDEX jobs_dedupe ON jobs(dedupe) WHERE dedupe IS NOT NULL AND status IN ('queued', 'running');

-- Small durable values: the Podping block cursor and the like.
CREATE TABLE kv (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

-- Client debug log for real-device testing: playback, visibility, Media
-- Session, interruptions, downloads, push receipt. No audio, no personal
-- content. Kept 14 days; admins read it as JSONL.
CREATE TABLE debug_events (
  id          INTEGER PRIMARY KEY,
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  at          INTEGER NOT NULL,           -- client time, ms
  received_at INTEGER NOT NULL,           -- server time, ms
  device      TEXT    NOT NULL DEFAULT '',-- random id per install
  kind        TEXT    NOT NULL,
  episode_id  INTEGER,
  ua          TEXT    NOT NULL DEFAULT '',
  data        TEXT    NOT NULL DEFAULT '{}'
);
CREATE INDEX debug_events_user ON debug_events(user_id, at);
CREATE INDEX debug_events_received ON debug_events(received_at);

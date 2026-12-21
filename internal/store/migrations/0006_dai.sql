-- Dynamically inserted ad detection (design notes: "Processing while you listen, and DAI").
-- One row per episode once checked; the spans are in Phon's copy (source seconds).
CREATE TABLE dai_results (
  episode_id INTEGER PRIMARY KEY REFERENCES episodes(id) ON DELETE CASCADE,
  show_id    INTEGER NOT NULL REFERENCES shows(id) ON DELETE CASCADE,
  asset_sha  TEXT    NOT NULL,              -- the copy the spans belong to
  method     TEXT    NOT NULL,              -- identical | diff | library | skipped | unrelated
  spans      TEXT    NOT NULL DEFAULT '[]', -- [{start, end}] inserted audio
  checked_at INTEGER NOT NULL
);
CREATE INDEX dai_results_show ON dai_results(show_id, checked_at);

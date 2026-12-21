-- Bookmarks ("Bookmark this moment"), synced like positions (native app request 10).
-- Deleted bookmarks stay as tombstones so other devices learn of the deletion through sync.
CREATE TABLE bookmarks (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  episode_id INTEGER NOT NULL REFERENCES episodes(id) ON DELETE CASCADE,
  client_id  TEXT    NOT NULL DEFAULT '',   -- the device's id for it: a retried POST is not a second bookmark
  position   REAL    NOT NULL,              -- source seconds
  note       TEXT    NOT NULL DEFAULT '',
  at         INTEGER NOT NULL,              -- when the listener bookmarked (client time, ms)
  created_at INTEGER NOT NULL,
  deleted    INTEGER NOT NULL DEFAULT 0,
  seq        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX bookmarks_user ON bookmarks(user_id, seq);
CREATE UNIQUE INDEX bookmarks_client ON bookmarks(user_id, client_id) WHERE client_id != '';

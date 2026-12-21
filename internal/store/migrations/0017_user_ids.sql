-- users.id has no AUTOINCREMENT, so SQLite would give a deleted account's id
-- to the next one, which then inherits rows keyed by the id without a
-- foreign key (the App Review demo marker, own-key chapters, AI markers).
-- Remember the highest id ever deleted; inserts allocate above it.
CREATE TRIGGER IF NOT EXISTS users_high_water AFTER DELETE ON users BEGIN
  INSERT INTO kv (key, value) VALUES ('users.high', CAST(OLD.id AS TEXT))
    ON CONFLICT(key) DO UPDATE SET value = CAST(max(CAST(value AS INTEGER), OLD.id) AS TEXT);
END;

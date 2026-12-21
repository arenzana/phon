-- Settings merge per key: the time each setting last
-- changed, as {"dotted.path": ms}; the latest change of a key wins.
ALTER TABLE users ADD COLUMN settings_times TEXT NOT NULL DEFAULT '{}';

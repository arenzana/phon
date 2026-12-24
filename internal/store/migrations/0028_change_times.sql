-- Change times for offline clients: a change made offline and sent later
-- must not overwrite a newer one from another device (last writer wins by
-- the time the change was made, as positions and user settings already do).
-- user_episodes.state_at already holds the state's time; queue_at is when the
-- episode was last moved within the Queue. subscriptions.settings_times maps
-- each per-show setting to when it was last changed (ms), like
-- users.settings_times. chapter_choices.updated_at and skip_rules.updated_at
-- already exist.
ALTER TABLE user_episodes ADD COLUMN queue_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE subscriptions ADD COLUMN settings_times TEXT NOT NULL DEFAULT '{}';

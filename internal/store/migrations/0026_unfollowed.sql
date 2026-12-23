-- When a show last lost its last subscriber (Unix ms; 0 while someone
-- follows it). Housekeeping sets and clears it, and removes the media files
-- of a show nobody has followed for a week (store.UnfollowedAudio). Shows
-- nobody followed before this migration start their week when it first runs.
ALTER TABLE shows ADD COLUMN unfollowed_at INTEGER NOT NULL DEFAULT 0;

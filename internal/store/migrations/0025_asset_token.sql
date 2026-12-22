-- A copy's ETag token, picked when its fetch starts, so a download streamed
-- from the growing copy and the finished file share one ETag. Existing copies
-- keep '' and an ETag from their content hash.
ALTER TABLE assets ADD COLUMN token TEXT NOT NULL DEFAULT '';

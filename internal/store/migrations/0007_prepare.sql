-- Learned listening (design notes: prepare what each person always plays).
-- prepare: auto (learned from what the person plays) | always | never.
ALTER TABLE subscriptions ADD COLUMN prepare TEXT NOT NULL DEFAULT 'auto';
-- What the server did ahead of time for a delivered episode: 0 nothing,
-- 1 downloaded and rendered ("usually"), 2 the full pipeline ("always").
ALTER TABLE user_episodes ADD COLUMN prepared INTEGER NOT NULL DEFAULT 0;

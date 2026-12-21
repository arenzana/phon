-- A job asked for again while it runs gets one queued follow-up: at most
-- one queued and one running job per dedupe value (it was one in all).
DROP INDEX jobs_dedupe;
CREATE UNIQUE INDEX jobs_dedupe ON jobs(dedupe, status) WHERE dedupe IS NOT NULL AND status IN ('queued', 'running');

ALTER TABLE jobs ADD COLUMN specification TEXT NOT NULL DEFAULT '{}';
ALTER TABLE jobs ADD COLUMN request_id TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN committed_rows INTEGER NOT NULL DEFAULT 0 CHECK (committed_rows >= 0);
ALTER TABLE jobs ADD COLUMN rejected_rows INTEGER NOT NULL DEFAULT 0 CHECK (rejected_rows >= 0);
ALTER TABLE jobs ADD COLUMN cancel_requested INTEGER NOT NULL DEFAULT 0 CHECK (cancel_requested IN (0, 1));

CREATE INDEX idx_jobs_status_created ON jobs(status, created_at);
CREATE INDEX idx_jobs_owner_created ON jobs(owner_user_id, created_at DESC);

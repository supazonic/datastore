-- Run this once against your PostgreSQL database before starting the service.
-- The table name must match Config.TableName (default: "download_jobs").

CREATE TABLE IF NOT EXISTS download_jobs (
    id            TEXT        PRIMARY KEY,
    status        TEXT        NOT NULL DEFAULT 'pending',
    file_path     TEXT        NOT NULL DEFAULT '',
    error_message TEXT        NOT NULL DEFAULT '',
    params        JSONB       NOT NULL DEFAULT '{}',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Speed up polling queries that filter by status.
CREATE INDEX IF NOT EXISTS idx_download_jobs_status     ON download_jobs (status);
CREATE INDEX IF NOT EXISTS idx_download_jobs_updated_at ON download_jobs (updated_at DESC);

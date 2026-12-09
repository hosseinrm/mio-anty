-- Retry backoff changes run_at, never the logical occurrence identity.
ALTER TABLE automation.scheduled_jobs ADD COLUMN occurrence_at timestamptz;
UPDATE automation.scheduled_jobs SET occurrence_at=run_at;
ALTER TABLE automation.scheduled_jobs ALTER COLUMN occurrence_at SET NOT NULL;

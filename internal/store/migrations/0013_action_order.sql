-- now() is identical within a transaction. A sequence preserves explicit
-- ban/unban and other desired-state operations queued in that transaction.
ALTER TABLE telegram.action_jobs ADD COLUMN queue_sequence bigint GENERATED ALWAYS AS IDENTITY;
CREATE UNIQUE INDEX action_sequence_unique ON telegram.action_jobs(queue_sequence);

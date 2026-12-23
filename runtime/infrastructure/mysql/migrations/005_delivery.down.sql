ALTER TABLE task_attempts DROP COLUMN resumed_at, DROP COLUMN traceparent, DROP COLUMN tracestate;
ALTER TABLE tasks DROP COLUMN traceparent, DROP COLUMN tracestate;
ALTER TABLE outbox_events DROP INDEX outbox_available, DROP COLUMN claim_token, DROP COLUMN claimed_at, DROP COLUMN last_error;

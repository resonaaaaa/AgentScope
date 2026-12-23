ALTER TABLE outbox_events
 ADD claim_token VARBINARY(36),
 ADD claimed_at DATETIME(6),
 ADD last_error VARCHAR(128),
 ADD KEY outbox_available(available_at,id,status);
ALTER TABLE tasks ADD traceparent VARBINARY(55), ADD tracestate VARBINARY(512);
ALTER TABLE task_attempts ADD resumed_at DATETIME(6), ADD traceparent VARBINARY(55), ADD tracestate VARBINARY(512);

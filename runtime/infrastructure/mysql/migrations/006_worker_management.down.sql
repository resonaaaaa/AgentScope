DROP TABLE IF EXISTS worker_heartbeats;

ALTER TABLE task_attempts
 DROP KEY idx_attempt_worker_created;

ALTER TABLE workers
 DROP COLUMN registration_id;

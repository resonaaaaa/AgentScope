DROP TABLE task_leases;
ALTER TABLE task_attempts DROP INDEX worker_claim, DROP COLUMN claim_id;
ALTER TABLE tasks DROP INDEX task_claim, DROP INDEX task_deadline,
 DROP COLUMN fencing_token, DROP COLUMN attempt_count, DROP COLUMN error_code;
DROP TABLE worker_capabilities;
DROP TABLE workers;

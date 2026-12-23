DROP TABLE task_results;
ALTER TABLE task_attempts DROP INDEX attempt_run, DROP COLUMN submission_hash;

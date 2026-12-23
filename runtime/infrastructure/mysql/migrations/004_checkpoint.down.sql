DROP TABLE task_effects;
ALTER TABLE task_attempts DROP COLUMN resume_checkpoint_id;
ALTER TABLE tasks DROP COLUMN selected_checkpoint_id;
DROP TABLE task_checkpoint_payloads;
DROP TABLE task_checkpoints;

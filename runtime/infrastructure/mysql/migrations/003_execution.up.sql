ALTER TABLE task_attempts ADD submission_hash BINARY(32),
 ADD UNIQUE KEY attempt_run(run_id);

CREATE TABLE task_results (
 task_id VARBINARY(36) PRIMARY KEY,
 attempt_id VARBINARY(36) NOT NULL UNIQUE,
 result MEDIUMBLOB NOT NULL,
 created_at DATETIME(6) NOT NULL,
 FOREIGN KEY(task_id) REFERENCES tasks(id),
 FOREIGN KEY(attempt_id) REFERENCES task_attempts(id)
) ENGINE=InnoDB;

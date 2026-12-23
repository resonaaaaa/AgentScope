CREATE TABLE task_checkpoints (
 id VARBINARY(36) PRIMARY KEY,
 task_id VARBINARY(36) NOT NULL,
 attempt_id VARBINARY(36) NOT NULL,
 request_id VARBINARY(128) NOT NULL,
 sequence BIGINT UNSIGNED NOT NULL,
 agent_type VARBINARY(128) NOT NULL,
 agent_version VARBINARY(64) NOT NULL,
 schema_version VARBINARY(64) NOT NULL,
 state_hash BINARY(32) NOT NULL,
 created_at DATETIME(6) NOT NULL,
 UNIQUE KEY checkpoint_sequence(task_id,sequence),
 UNIQUE KEY checkpoint_request(attempt_id,request_id),
 FOREIGN KEY(task_id) REFERENCES tasks(id),
 FOREIGN KEY(attempt_id) REFERENCES task_attempts(id)
) ENGINE=InnoDB;

CREATE TABLE task_checkpoint_payloads (
 checkpoint_id VARBINARY(36) PRIMARY KEY,
 state MEDIUMBLOB NOT NULL,
 FOREIGN KEY(checkpoint_id) REFERENCES task_checkpoints(id) ON DELETE CASCADE
) ENGINE=InnoDB;

ALTER TABLE tasks ADD selected_checkpoint_id VARBINARY(36);
ALTER TABLE task_attempts ADD resume_checkpoint_id VARBINARY(36);

CREATE TABLE task_effects (
 task_id VARBINARY(36) NOT NULL,
 effect_key VARBINARY(128) NOT NULL,
 attempt_id VARBINARY(36) NOT NULL,
 output MEDIUMBLOB NOT NULL,
 output_hash BINARY(32) NOT NULL,
 created_at DATETIME(6) NOT NULL,
 PRIMARY KEY(task_id,effect_key),
 FOREIGN KEY(task_id) REFERENCES tasks(id),
 FOREIGN KEY(attempt_id) REFERENCES task_attempts(id)
) ENGINE=InnoDB;

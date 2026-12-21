CREATE TABLE tasks (
 id VARBINARY(36) PRIMARY KEY, owner_id VARBINARY(64) NOT NULL,
 agent_type VARBINARY(128) NOT NULL, agent_version VARBINARY(64) NOT NULL, schema_version VARBINARY(64) NOT NULL,
 input MEDIUMBLOB, config MEDIUMBLOB,
 priority INT NOT NULL, max_attempts INT NOT NULL, timeout_seconds BIGINT NOT NULL, deadline_at DATETIME(6),
 status VARCHAR(32) NOT NULL, current_attempt_id VARBINARY(36), version BIGINT UNSIGNED NOT NULL,
 created_at DATETIME(6) NOT NULL, updated_at DATETIME(6) NOT NULL, started_at DATETIME(6), finished_at DATETIME(6),
 KEY idx_tasks_owner_created(owner_id,created_at,id),
 KEY idx_tasks_status_priority(status,priority,created_at,id),
 CHECK ((input IS NULL AND config IS NULL) OR (input IS NOT NULL AND config IS NOT NULL))
) ENGINE=InnoDB;

CREATE TABLE task_payloads (
 task_id VARBINARY(36) PRIMARY KEY, input LONGBLOB NOT NULL, config LONGBLOB NOT NULL,
 FOREIGN KEY(task_id) REFERENCES tasks(id)
) ENGINE=InnoDB;

CREATE TABLE task_attempts (
 id VARBINARY(36) PRIMARY KEY, task_id VARBINARY(36) NOT NULL, worker_id VARBINARY(64), run_id VARBINARY(36),
 attempt_number INT NOT NULL, fencing_token BIGINT UNSIGNED NOT NULL DEFAULT 0,
 status VARCHAR(32) NOT NULL, started_at DATETIME(6), finished_at DATETIME(6),
 error_code VARCHAR(64), error_message TEXT, created_at DATETIME(6) NOT NULL,
 UNIQUE KEY uq_attempt(task_id,attempt_number), KEY idx_attempt_created(task_id,created_at),
 FOREIGN KEY(task_id) REFERENCES tasks(id)
) ENGINE=InnoDB;

CREATE TABLE task_events (
 id VARBINARY(36) PRIMARY KEY,task_id VARBINARY(36) NOT NULL, sequence BIGINT UNSIGNED NOT NULL,
 event_type VARCHAR(64) NOT NULL,payload JSON NOT NULL,created_at DATETIME(6) NOT NULL,
 UNIQUE KEY uq_sequence(task_id,sequence), KEY idx_event_created(task_id,created_at),
 FOREIGN KEY(task_id) REFERENCES tasks(id)
) ENGINE=InnoDB;

CREATE TABLE task_idempotency (
 owner_id VARBINARY(64) NOT NULL,idempotency_key VARBINARY(128) NOT NULL,
 request_hash CHAR(64) NOT NULL,task_id VARBINARY(36) NOT NULL,
 created_at DATETIME(6) NOT NULL,expires_at DATETIME(6) NOT NULL,
 PRIMARY KEY(owner_id,idempotency_key), KEY idx_expiry(expires_at)
) ENGINE=InnoDB;

CREATE TABLE outbox_events (
 id VARBINARY(36) PRIMARY KEY,event_id VARBINARY(36) NOT NULL UNIQUE,status VARCHAR(32) NOT NULL DEFAULT 'pending',
 attempts INT NOT NULL DEFAULT 0,available_at DATETIME(6) NOT NULL,published_at DATETIME(6),created_at DATETIME(6) NOT NULL,
 KEY idx_dispatch(status,available_at,id), FOREIGN KEY(event_id) REFERENCES task_events(id)
) ENGINE=InnoDB;

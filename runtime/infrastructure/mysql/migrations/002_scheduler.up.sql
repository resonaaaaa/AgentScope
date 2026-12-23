CREATE TABLE workers (
 id VARBINARY(64) PRIMARY KEY,
 status VARCHAR(16) NOT NULL,
 max_concurrency INT UNSIGNED NOT NULL,
 registered_at DATETIME(6) NOT NULL,
 last_heartbeat_at DATETIME(6) NOT NULL,
 KEY worker_liveness(status,last_heartbeat_at)
) ENGINE=InnoDB;

CREATE TABLE worker_capabilities (
 worker_id VARBINARY(64) NOT NULL,
 agent_type VARBINARY(128) NOT NULL,
 agent_version VARBINARY(64) NOT NULL,
 schema_version VARBINARY(64) NOT NULL,
 PRIMARY KEY(worker_id,agent_type,agent_version,schema_version),
 FOREIGN KEY(worker_id) REFERENCES workers(id)
) ENGINE=InnoDB;

ALTER TABLE tasks ADD fencing_token BIGINT UNSIGNED NOT NULL DEFAULT 0,
 ADD attempt_count INT UNSIGNED NOT NULL DEFAULT 0,
 ADD error_code VARCHAR(64),
 ADD KEY task_claim(status,priority DESC,created_at,id),
 ADD KEY task_deadline(status,deadline_at,id);

ALTER TABLE task_attempts ADD claim_id VARBINARY(128),
 ADD UNIQUE KEY worker_claim(worker_id,claim_id);

UPDATE tasks t JOIN (SELECT task_id,MAX(attempt_number) n,MAX(fencing_token) f
 FROM task_attempts GROUP BY task_id) a ON a.task_id=t.id
 SET t.attempt_count=a.n,t.fencing_token=a.f;

CREATE TABLE task_leases (
 task_id VARBINARY(36) PRIMARY KEY,
 attempt_id VARBINARY(36) NOT NULL UNIQUE,
 worker_id VARBINARY(64) NOT NULL,
 fencing_token BIGINT UNSIGNED NOT NULL,
 expires_at DATETIME(6) NOT NULL,
 renewed_at DATETIME(6) NOT NULL,
 created_at DATETIME(6) NOT NULL,
 KEY lease_expiration(expires_at,task_id),
 KEY lease_capacity(worker_id,expires_at),
 FOREIGN KEY(task_id) REFERENCES tasks(id),
 FOREIGN KEY(attempt_id) REFERENCES task_attempts(id),
 FOREIGN KEY(worker_id) REFERENCES workers(id)
) ENGINE=InnoDB;

ALTER TABLE workers
 ADD registration_id VARBINARY(64) NOT NULL DEFAULT '';

UPDATE workers
 SET registration_id = UUID()
 WHERE registration_id = '';

ALTER TABLE task_attempts
 ADD KEY idx_attempt_worker_created(worker_id,created_at,id);

CREATE TABLE worker_heartbeats (
 id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
 worker_id VARBINARY(64) NOT NULL,
 registration_id VARBINARY(64) NOT NULL,
 registered_at DATETIME(6) NOT NULL,
 status VARCHAR(16) NOT NULL,
 received_at DATETIME(6) NOT NULL,
 KEY idx_worker_heartbeats_lookup(worker_id,received_at,id),
 KEY idx_worker_heartbeats_cleanup(received_at,id),
 FOREIGN KEY(worker_id) REFERENCES workers(id)
) ENGINE=InnoDB;

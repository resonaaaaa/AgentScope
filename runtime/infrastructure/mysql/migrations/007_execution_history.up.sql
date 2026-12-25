ALTER TABLE task_checkpoints
 ADD state_bytes BIGINT UNSIGNED NULL;

UPDATE task_checkpoints c
 JOIN task_checkpoint_payloads p ON p.checkpoint_id = c.id
 SET c.state_bytes = OCTET_LENGTH(p.state)
 WHERE c.state_bytes IS NULL;

ALTER TABLE task_effects
 ADD effect_id VARBINARY(36) NOT NULL DEFAULT '';

UPDATE task_effects
 SET effect_id = UUID()
 WHERE effect_id = '';

ALTER TABLE task_effects
 ADD UNIQUE KEY uq_task_effect_id(effect_id),
 ADD KEY idx_task_effects_created(task_id,created_at,effect_id);

CREATE TABLE task_effect_accesses (
 seq BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
 task_id VARBINARY(36) NOT NULL,
 effect_key_hash BINARY(32) NOT NULL,
 effect_id VARBINARY(36) NULL,
 attempt_id VARBINARY(36) NOT NULL,
 action VARCHAR(16) NOT NULL,
 outcome VARCHAR(16) NOT NULL,
 created_at DATETIME(6) NOT NULL,
 KEY idx_effect_accesses_task_seq(task_id,seq),
 KEY idx_effect_accesses_effect_seq(task_id,effect_id,seq),
 KEY idx_effect_accesses_key_seq(task_id,effect_key_hash,seq),
 FOREIGN KEY(task_id) REFERENCES tasks(id),
 FOREIGN KEY(attempt_id) REFERENCES task_attempts(id)
) ENGINE=InnoDB;

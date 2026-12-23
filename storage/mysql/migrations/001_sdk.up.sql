CREATE TABLE sdk_runs (
    run_id VARBINARY(255) PRIMARY KEY,
    options LONGBLOB NOT NULL,
    last_sequence BIGINT UNSIGNED NOT NULL,
    outcome LONGBLOB NULL,
    agent_type VARBINARY(255) NOT NULL,
    agent_version VARBINARY(255) NOT NULL,
    status VARBINARY(32) NOT NULL DEFAULT 'running',
    started_ns BIGINT NOT NULL,
    finished_ns BIGINT NULL,
    pending BIGINT UNSIGNED NOT NULL DEFAULT 0,
    complete BOOLEAN NOT NULL DEFAULT FALSE,
    KEY by_start (started_ns,run_id),
    KEY by_status (status,started_ns,run_id),
    KEY by_agent (agent_type,started_ns,run_id)
) ENGINE=InnoDB;

CREATE TABLE sdk_events (
    run_id VARBINARY(255) NOT NULL,
    seq BIGINT UNSIGNED NOT NULL,
    event_id VARBINARY(255) NOT NULL,
    event_data LONGBLOB NOT NULL,
    PRIMARY KEY (run_id, seq),
    UNIQUE KEY sdk_event_identity (run_id, event_id),
    FOREIGN KEY (run_id) REFERENCES sdk_runs(run_id) ON DELETE CASCADE
) ENGINE=InnoDB;

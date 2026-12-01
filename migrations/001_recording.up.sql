CREATE TABLE runs (
    id VARBINARY(255) PRIMARY KEY,
    agent_type VARCHAR(255) NOT NULL,
    agent_version VARCHAR(255) NOT NULL,
    input LONGTEXT NOT NULL,
    config LONGTEXT NULL CHECK (JSON_VALID(config)),
    status ENUM('running', 'succeeded', 'failed') NOT NULL,
    recording_status ENUM('pending', 'complete', 'failed') NOT NULL,
    output LONGTEXT NULL CHECK (JSON_VALID(output)),
    run_error JSON NULL,
    recording_error JSON NULL,
    started_at DATETIME(6) NOT NULL,
    finished_at DATETIME(6) NULL,
    last_sequence BIGINT UNSIGNED NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE execution_events (
    event_id BINARY(16) NOT NULL,
    run_id VARBINARY(255) NOT NULL,
    `sequence` BIGINT UNSIGNED NOT NULL,
    kind ENUM('run_started', 'model_call_started', 'model_call_finished',
              'tool_call_started', 'tool_call_finished', 'run_finished') NOT NULL,
    call_id VARBINARY(255) NULL,
    at DATETIME(6) NOT NULL,
    payload JSON NOT NULL,
    payload_bytes LONGBLOB NOT NULL,
    UNIQUE KEY uq_event_id (event_id),
    UNIQUE KEY uq_run_sequence (run_id, `sequence`),
    KEY ix_run_call (run_id, call_id, `sequence`),
    CONSTRAINT fk_events_run FOREIGN KEY (run_id) REFERENCES runs(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE sdk_runs (
    run_id VARBINARY(255) PRIMARY KEY,
    options LONGBLOB NOT NULL,
    last_sequence BIGINT UNSIGNED NOT NULL,
    outcome LONGBLOB NULL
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

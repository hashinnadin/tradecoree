ALTER TABLE matching_commands
    ADD COLUMN partition_id INTEGER;

ALTER TABLE matching_commands
    ADD CONSTRAINT chk_matching_commands_partition_id
    CHECK (partition_id >= 0);

CREATE INDEX idx_matching_commands_pending_partition_claim
    ON matching_commands (partition_id, available_at, created_at, id)
    WHERE status = 'PENDING';

CREATE INDEX idx_matching_commands_processing_partition_claim
    ON matching_commands (partition_id, locked_until, available_at, created_at, id)
    WHERE status = 'PROCESSING' AND locked_until IS NOT NULL;

CREATE TABLE partition_ownership (
    partition_id INTEGER PRIMARY KEY CHECK (partition_id >= 0),
    owner_id VARCHAR(120),
    lease_until TIMESTAMPTZ NOT NULL,
    fencing_token BIGINT NOT NULL CHECK (fencing_token > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX idx_partition_ownership_active_lease
    ON partition_ownership (lease_until)
    WHERE owner_id IS NOT NULL;

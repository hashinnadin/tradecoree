CREATE TABLE matching_commands (
    id UUID PRIMARY KEY,
    order_id UUID NOT NULL REFERENCES orders(id),
    symbol VARCHAR(20) NOT NULL,
    status VARCHAR(24) NOT NULL DEFAULT 'PENDING',
    attempts INTEGER NOT NULL DEFAULT 0,
    available_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    claimed_at TIMESTAMPTZ,
    locked_until TIMESTAMPTZ,
    claim_token UUID,
    last_error_code VARCHAR(40),
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),

    CONSTRAINT uq_matching_commands_order UNIQUE (order_id),
    CONSTRAINT chk_matching_commands_status
        CHECK (status IN ('PENDING', 'PROCESSING', 'SUCCEEDED', 'PERMANENT_FAILURE', 'CANCELLED')),
    CONSTRAINT chk_matching_commands_attempts
        CHECK (attempts >= 0)
);

CREATE INDEX idx_matching_commands_claim
    ON matching_commands (available_at, created_at, id)
    WHERE status IN ('PENDING', 'PROCESSING');

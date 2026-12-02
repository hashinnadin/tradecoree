CREATE TABLE wallet_operations (
    id UUID PRIMARY KEY,
    order_id UUID NOT NULL REFERENCES orders(id),
    user_id UUID NOT NULL,
    operation_type VARCHAR(10) NOT NULL,
    status VARCHAR(24) NOT NULL DEFAULT 'PENDING',
    amount_paise BIGINT NOT NULL,
    idempotency_key VARCHAR(100) NOT NULL UNIQUE,
    attempts INTEGER NOT NULL DEFAULT 0,
    available_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    locked_until TIMESTAMPTZ,
    claim_token UUID,
    last_error_code VARCHAR(40),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),

    CONSTRAINT chk_wallet_operations_type
        CHECK (operation_type IN ('RESERVE', 'RELEASE')),
    CONSTRAINT chk_wallet_operations_status
        CHECK (status IN ('PENDING', 'PROCESSING', 'SUCCEEDED', 'PERMANENT_FAILURE', 'CANCELLED')),
    CONSTRAINT chk_wallet_operations_amount
        CHECK (amount_paise > 0),
    CONSTRAINT chk_wallet_operations_attempts
        CHECK (attempts >= 0),
    CONSTRAINT uq_wallet_operations_order_type
        UNIQUE (order_id, operation_type)
);

CREATE INDEX idx_wallet_operations_claim
    ON wallet_operations (available_at, created_at, id)
    WHERE status IN ('PENDING', 'PROCESSING');

CREATE INDEX idx_wallet_operations_order
    ON wallet_operations (order_id, operation_type, status);

DROP INDEX IF EXISTS idx_orders_expiry;
CREATE INDEX idx_orders_expiry
    ON orders (expire_at, id)
    WHERE expire_at IS NOT NULL
      AND status IN ('PENDING', 'RESERVED', 'OPEN', 'PARTIALLY_FILLED');

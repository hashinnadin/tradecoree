CREATE TABLE portfolio_operations (
    id UUID PRIMARY KEY,
    order_id UUID NOT NULL REFERENCES orders(id),
    user_id UUID NOT NULL,
    operation_type VARCHAR(10) NOT NULL,
    status VARCHAR(24) NOT NULL DEFAULT 'PENDING',
    symbol VARCHAR(20) NOT NULL,
    quantity BIGINT NOT NULL,
    idempotency_key VARCHAR(100) NOT NULL UNIQUE,
    attempts INTEGER NOT NULL DEFAULT 0,
    available_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    locked_until TIMESTAMPTZ,
    claim_token UUID,
    last_error_code VARCHAR(40),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT chk_portfolio_operations_type CHECK (operation_type IN ('RESERVE', 'RELEASE')),
    CONSTRAINT chk_portfolio_operations_status CHECK (status IN ('PENDING', 'PROCESSING', 'SUCCEEDED', 'PERMANENT_FAILURE', 'CANCELLED')),
    CONSTRAINT chk_portfolio_operations_quantity CHECK (quantity > 0),
    CONSTRAINT chk_portfolio_operations_attempts CHECK (attempts >= 0),
    CONSTRAINT uq_portfolio_operations_order_type UNIQUE (order_id, operation_type)
);

CREATE INDEX idx_portfolio_operations_claim ON portfolio_operations (available_at, created_at, id)
    WHERE status IN ('PENDING', 'PROCESSING');
CREATE INDEX idx_portfolio_operations_order ON portfolio_operations (order_id, operation_type, status);

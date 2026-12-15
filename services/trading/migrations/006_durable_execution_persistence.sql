CREATE TABLE execution_events (
    id UUID PRIMARY KEY,
    symbol VARCHAR(20) NOT NULL,
    buy_order_id UUID NOT NULL REFERENCES orders(id),
    sell_order_id UUID NOT NULL REFERENCES orders(id),
    quantity BIGINT NOT NULL,
    price_paise BIGINT NOT NULL,
    notional_paise BIGINT NOT NULL,
    executed_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),

    CONSTRAINT chk_execution_events_distinct_orders
        CHECK (buy_order_id <> sell_order_id),
    CONSTRAINT chk_execution_events_quantity
        CHECK (quantity > 0),
    CONSTRAINT chk_execution_events_price
        CHECK (price_paise > 0),
    CONSTRAINT chk_execution_events_notional
        CHECK (notional_paise > 0)
);

CREATE INDEX idx_execution_events_buy_order
    ON execution_events (buy_order_id, executed_at, id);
CREATE INDEX idx_execution_events_sell_order
    ON execution_events (sell_order_id, executed_at, id);

ALTER TABLE fills
    ADD COLUMN canonical_execution_id UUID
        REFERENCES execution_events(id);

CREATE INDEX idx_fills_canonical_execution
    ON fills (canonical_execution_id)
    WHERE canonical_execution_id IS NOT NULL;

CREATE TABLE execution_settlement_operations (
    id UUID PRIMARY KEY,
    execution_id UUID NOT NULL REFERENCES execution_events(id),
    order_id UUID NOT NULL REFERENCES orders(id),
    user_id UUID NOT NULL,
    target VARCHAR(12) NOT NULL,
    operation_type VARCHAR(20) NOT NULL,
    symbol VARCHAR(20) NOT NULL,
    side VARCHAR(10) NOT NULL,
    quantity BIGINT NOT NULL,
    price_paise BIGINT NOT NULL,
    amount_paise BIGINT NOT NULL,
    idempotency_key VARCHAR(120) NOT NULL UNIQUE,
    status VARCHAR(24) NOT NULL DEFAULT 'PENDING',
    attempts INTEGER NOT NULL DEFAULT 0,
    available_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    locked_until TIMESTAMPTZ,
    claim_token UUID,
    last_error_code VARCHAR(40),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),

    CONSTRAINT chk_execution_settlement_target
        CHECK (target IN ('WALLET', 'PORTFOLIO')),
    CONSTRAINT chk_execution_settlement_operation_type
        CHECK (operation_type IN ('BUY_SETTLEMENT', 'SELL_SETTLEMENT')),
    CONSTRAINT chk_execution_settlement_side
        CHECK (side IN ('BUY', 'SELL')),
    CONSTRAINT chk_execution_settlement_operation_side
        CHECK (
            (operation_type = 'BUY_SETTLEMENT' AND side = 'BUY')
            OR (operation_type = 'SELL_SETTLEMENT' AND side = 'SELL')
        ),
    CONSTRAINT chk_execution_settlement_status
        CHECK (status IN ('PENDING', 'PROCESSING', 'SUCCEEDED', 'PERMANENT_FAILURE')),
    CONSTRAINT chk_execution_settlement_quantity
        CHECK (quantity > 0),
    CONSTRAINT chk_execution_settlement_price
        CHECK (price_paise > 0),
    CONSTRAINT chk_execution_settlement_amount
        CHECK (amount_paise > 0),
    CONSTRAINT chk_execution_settlement_attempts
        CHECK (attempts >= 0),
    CONSTRAINT uq_execution_settlement_leg
        UNIQUE (execution_id, target, order_id)
);

CREATE INDEX idx_execution_settlement_claim
    ON execution_settlement_operations (available_at, created_at, id)
    WHERE status IN ('PENDING', 'PROCESSING');

CREATE INDEX idx_execution_settlement_order
    ON execution_settlement_operations (order_id, target, status);

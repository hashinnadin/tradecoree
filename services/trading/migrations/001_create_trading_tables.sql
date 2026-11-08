CREATE TABLE IF NOT EXISTS orders (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL,
    idempotency_key VARCHAR(100) NOT NULL,
    request_hash VARCHAR(64) NOT NULL,
    symbol VARCHAR(20) NOT NULL,
    side VARCHAR(10) NOT NULL,
    type VARCHAR(10) NOT NULL,
    status VARCHAR(20) NOT NULL,
    quantity BIGINT NOT NULL,
    filled_quantity BIGINT NOT NULL DEFAULT 0,
    limit_price_paise BIGINT,
    average_fill_price_paise BIGINT,
    reserved_cash_paise BIGINT NOT NULL DEFAULT 0,
    reserved_quantity BIGINT NOT NULL DEFAULT 0,
    reject_code VARCHAR(100),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    accepted_at TIMESTAMPTZ,
    closed_at TIMESTAMPTZ,
    version BIGINT NOT NULL DEFAULT 1,

    CONSTRAINT uq_orders_user_idempotency
        UNIQUE (user_id, idempotency_key),
    CONSTRAINT chk_orders_side
        CHECK (side IN ('BUY', 'SELL')),
    CONSTRAINT chk_orders_type
        CHECK (type IN ('MARKET', 'LIMIT')),
    CONSTRAINT chk_orders_status
        CHECK (status IN (
            'PENDING', 'RESERVED', 'OPEN', 'PARTIALLY_FILLED',
            'FILLED', 'CANCELLED', 'REJECTED'
        )),
    CONSTRAINT chk_orders_quantity
        CHECK (quantity > 0),
    CONSTRAINT chk_orders_filled_quantity
        CHECK (filled_quantity >= 0 AND filled_quantity <= quantity),
    CONSTRAINT chk_orders_reserved_cash
        CHECK (reserved_cash_paise >= 0),
    CONSTRAINT chk_orders_reserved_quantity
        CHECK (reserved_quantity >= 0),
    CONSTRAINT chk_orders_version
        CHECK (version > 0),
    CONSTRAINT chk_orders_limit_price
        CHECK (
            (type = 'MARKET' AND limit_price_paise IS NULL)
            OR (type = 'LIMIT' AND limit_price_paise > 0)
        )
);

CREATE INDEX IF NOT EXISTS idx_orders_user_created
    ON orders (user_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_orders_user_status_created
    ON orders (user_id, status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_orders_symbol_status
    ON orders (symbol, status);

CREATE INDEX IF NOT EXISTS idx_orders_recovery
    ON orders (updated_at)
    WHERE status IN ('PENDING', 'RESERVED');

CREATE TABLE IF NOT EXISTS fills (
    id UUID PRIMARY KEY,
    execution_id VARCHAR(100) NOT NULL UNIQUE,
    order_id UUID NOT NULL REFERENCES orders(id),
    quantity BIGINT NOT NULL,
    price_paise BIGINT NOT NULL,
    executed_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_fills_quantity
        CHECK (quantity > 0),
    CONSTRAINT chk_fills_price
        CHECK (price_paise > 0)
);

CREATE INDEX IF NOT EXISTS idx_fills_order_executed
    ON fills (order_id, executed_at, id);

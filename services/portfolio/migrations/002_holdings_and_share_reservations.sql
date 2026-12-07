CREATE TABLE holdings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL,
    symbol TEXT NOT NULL CHECK (symbol ~ '^[A-Z0-9][A-Z0-9._-]{0,31}$'),
    total_quantity BIGINT NOT NULL DEFAULT 0 CHECK (total_quantity >= 0),
    reserved_quantity BIGINT NOT NULL DEFAULT 0 CHECK (reserved_quantity >= 0),
    average_buy_price_paise BIGINT NOT NULL DEFAULT 0 CHECK (average_buy_price_paise >= 0),
    version BIGINT NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT holdings_reserved_not_over_total CHECK (reserved_quantity <= total_quantity),
    CONSTRAINT holdings_user_symbol_unique UNIQUE (user_id, symbol)
);

CREATE TABLE share_reservations (
    order_id UUID PRIMARY KEY,
    user_id UUID NOT NULL,
    symbol TEXT NOT NULL CHECK (symbol ~ '^[A-Z0-9][A-Z0-9._-]{0,31}$'),
    initial_quantity BIGINT NOT NULL CHECK (initial_quantity > 0),
    consumed_quantity BIGINT NOT NULL DEFAULT 0 CHECK (consumed_quantity >= 0),
    released_quantity BIGINT NOT NULL DEFAULT 0 CHECK (released_quantity >= 0),
    remaining_quantity BIGINT NOT NULL CHECK (remaining_quantity >= 0),
    idempotency_key TEXT NOT NULL UNIQUE CHECK (length(idempotency_key) BETWEEN 1 AND 200),
    status TEXT NOT NULL CHECK (status IN ('ACTIVE', 'RELEASED')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT share_reservation_quantities_consistent CHECK (
        consumed_quantity + released_quantity + remaining_quantity = initial_quantity
    ),
    CONSTRAINT share_reservation_released_status_consistent CHECK (
        (status = 'ACTIVE' AND remaining_quantity > 0) OR
        (status = 'RELEASED' AND remaining_quantity = 0)
    )
);

CREATE INDEX ix_share_reservations_user_status ON share_reservations (user_id, status);

CREATE TABLE holdings_ledger (
    id BIGSERIAL PRIMARY KEY,
    user_id UUID NOT NULL,
    symbol TEXT NOT NULL,
    order_id UUID NOT NULL,
    operation_type TEXT NOT NULL CHECK (operation_type IN ('RESERVE', 'RELEASE')),
    quantity BIGINT NOT NULL CHECK (quantity >= 0),
    total_quantity_delta BIGINT NOT NULL,
    reserved_quantity_delta BIGINT NOT NULL,
    idempotency_key TEXT NOT NULL UNIQUE CHECK (length(idempotency_key) BETWEEN 1 AND 200),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX ix_holdings_ledger_user_created ON holdings_ledger (user_id, created_at DESC);
CREATE INDEX ix_holdings_ledger_symbol_created ON holdings_ledger (symbol, created_at DESC);
CREATE INDEX ix_holdings_ledger_order_created ON holdings_ledger (order_id, created_at DESC);
CREATE INDEX ix_holdings_ledger_created ON holdings_ledger (created_at DESC);

CREATE FUNCTION reject_holdings_ledger_mutation() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'holdings_ledger is append-only';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER holdings_ledger_append_only
BEFORE UPDATE OR DELETE ON holdings_ledger
FOR EACH ROW EXECUTE FUNCTION reject_holdings_ledger_mutation();

CREATE TRIGGER holdings_ledger_no_truncate
BEFORE TRUNCATE ON holdings_ledger
FOR EACH STATEMENT EXECUTE FUNCTION reject_holdings_ledger_mutation();

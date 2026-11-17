ALTER TABLE orders
    ADD COLUMN time_in_force VARCHAR(3) NOT NULL DEFAULT 'GTC',
    ADD COLUMN expire_at TIMESTAMPTZ;

ALTER TABLE orders
    DROP CONSTRAINT chk_orders_status,
    ADD CONSTRAINT chk_orders_status
        CHECK (status IN (
            'PENDING', 'RESERVED', 'OPEN', 'PARTIALLY_FILLED',
            'FILLED', 'CANCELLED', 'REJECTED', 'EXPIRED'
        )),
    ADD CONSTRAINT chk_orders_time_in_force
        CHECK (time_in_force IN ('DAY', 'GTC', 'GTD')),
    ADD CONSTRAINT chk_orders_expiry
        CHECK (
            (time_in_force = 'GTC' AND expire_at IS NULL)
            OR (time_in_force IN ('DAY', 'GTD') AND expire_at IS NOT NULL)
        );

CREATE INDEX idx_orders_expiry
    ON orders (expire_at, id)
    WHERE expire_at IS NOT NULL
      AND status IN ('PENDING', 'OPEN', 'PARTIALLY_FILLED');

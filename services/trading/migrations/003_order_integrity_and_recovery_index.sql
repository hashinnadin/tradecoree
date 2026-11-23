ALTER TABLE orders
    DROP CONSTRAINT chk_orders_limit_price,
    ADD CONSTRAINT chk_orders_limit_price
        CHECK (
            (type = 'MARKET' AND limit_price_paise IS NULL)
            OR (type = 'LIMIT' AND limit_price_paise IS NOT NULL AND limit_price_paise > 0)
        ),
    ADD CONSTRAINT chk_orders_status_fill_consistency
        CHECK (
            (status IN ('PENDING', 'RESERVED', 'OPEN', 'REJECTED') AND filled_quantity = 0)
            OR (status = 'PARTIALLY_FILLED' AND filled_quantity > 0 AND filled_quantity < quantity)
            OR (status = 'FILLED' AND filled_quantity = quantity)
            OR (status IN ('CANCELLED', 'EXPIRED') AND filled_quantity < quantity)
        ),
    ADD CONSTRAINT chk_orders_average_fill_price
        CHECK (
            (filled_quantity = 0 AND average_fill_price_paise IS NULL)
            OR (filled_quantity > 0 AND average_fill_price_paise IS NOT NULL AND average_fill_price_paise > 0)
        );

DROP INDEX IF EXISTS idx_orders_recovery;
CREATE INDEX idx_orders_recovery
    ON orders (created_at, id)
    WHERE status IN ('PENDING', 'RESERVED', 'OPEN', 'PARTIALLY_FILLED');

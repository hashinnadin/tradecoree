ALTER TABLE wallet_transactions
    DROP CONSTRAINT IF EXISTS chk_wallet_transaction_type;

ALTER TABLE wallet_transactions
    ADD CONSTRAINT chk_wallet_transaction_type
    CHECK (type IN ('DEPOSIT', 'WITHDRAW', 'RESERVE', 'RELEASE', 'SETTLE'));

CREATE UNIQUE INDEX IF NOT EXISTS idx_wallet_transactions_one_reservation_per_order
    ON wallet_transactions (wallet_id, order_id)
    WHERE type = 'RESERVE' AND order_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_wallet_transactions_one_settlement_per_order
    ON wallet_transactions (wallet_id, order_id)
    WHERE type = 'SETTLE' AND order_id IS NOT NULL;

CREATE OR REPLACE FUNCTION reject_wallet_transaction_mutation()
RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'wallet transaction history is append-only'
        USING ERRCODE = '55000';
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_transactions_immutable ON wallet_transactions;
CREATE TRIGGER wallet_transactions_immutable
    BEFORE UPDATE OR DELETE ON wallet_transactions
    FOR EACH ROW EXECUTE FUNCTION reject_wallet_transaction_mutation();

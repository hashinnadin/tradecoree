-- The migration runner checks for within-wallet duplicates before this runs.
-- Existing transaction rows remain untouched; only the uniqueness rule changes.
ALTER TABLE wallet_transactions
    DROP CONSTRAINT IF EXISTS wallet_transactions_idempotency_key_key;

DROP INDEX IF EXISTS idx_wallet_transactions_idempotency_key;

CREATE UNIQUE INDEX IF NOT EXISTS idx_wallet_transactions_wallet_idempotency
    ON wallet_transactions (wallet_id, idempotency_key);

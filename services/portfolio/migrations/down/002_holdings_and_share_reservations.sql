DELETE FROM portfolio_schema_migrations WHERE version = 2;
DROP TABLE IF EXISTS holdings_ledger;
DROP FUNCTION IF EXISTS reject_holdings_ledger_mutation();
DROP TABLE IF EXISTS share_reservations;
DROP TABLE IF EXISTS holdings;

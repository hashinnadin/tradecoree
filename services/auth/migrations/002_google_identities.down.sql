DROP TABLE IF EXISTS google_identities;
-- Restore NOT NULL only when no Google-only users remain. Rollback requires
-- migrating those accounts to a local password before applying this migration.
ALTER TABLE users ALTER COLUMN password_hash SET NOT NULL;

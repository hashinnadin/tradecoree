package migrations

import (
	"embed"
	"fmt"

	"gorm.io/gorm"
)

//go:embed *.sql
var files embed.FS

const initialSchemaVersion = 1
const walletScopedIdempotencyVersion = 2
const settlementAndLedgerVersion = 3

// Apply installs any wallet schema migrations that have not been applied.
func Apply(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// Serialize startup migrations across service replicas and test packages.
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", int64(walletMigrationLockID)).Error; err != nil {
			return fmt.Errorf("lock wallet migrations: %w", err)
		}

		if err := tx.Exec(`
			CREATE TABLE IF NOT EXISTS wallet_schema_migrations (
				version INTEGER PRIMARY KEY,
				applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			)
		`).Error; err != nil {
			return fmt.Errorf("create wallet migration table: %w", err)
		}

		applied, err := migrationApplied(tx, initialSchemaVersion)
		if err != nil {
			return err
		}
		if !applied {
			schema, err := files.ReadFile("001_create_wallet_tables.sql")
			if err != nil {
				return fmt.Errorf("read initial wallet schema: %w", err)
			}
			if err := tx.Exec(string(schema)).Error; err != nil {
				return fmt.Errorf("apply initial wallet schema: %w", err)
			}
			if err := recordMigration(tx, initialSchemaVersion); err != nil {
				return fmt.Errorf("record initial wallet schema: %w", err)
			}
		}

		applied, err = migrationApplied(tx, walletScopedIdempotencyVersion)
		if err != nil {
			return err
		}
		if !applied {
			// Do not remove or rewrite transactions. Refuse the index change if
			// existing rows would violate the new per-wallet uniqueness rule.
			var duplicates bool
			if err := tx.Raw(`
				SELECT EXISTS (
					SELECT 1 FROM wallet_transactions
					GROUP BY wallet_id, idempotency_key HAVING COUNT(*) > 1
				)
			`).Scan(&duplicates).Error; err != nil {
				return fmt.Errorf("check wallet idempotency data: %w", err)
			}
			if duplicates {
				return fmt.Errorf("cannot apply wallet migration %d: duplicate idempotency keys exist within a wallet", walletScopedIdempotencyVersion)
			}

			migrationV2, err := files.ReadFile("002_wallet_scoped_idempotency.sql")
			if err != nil {
				return fmt.Errorf("read wallet idempotency migration: %w", err)
			}
			if err := tx.Exec(string(migrationV2)).Error; err != nil {
				return fmt.Errorf("apply wallet idempotency migration: %w", err)
			}
			if err := recordMigration(tx, walletScopedIdempotencyVersion); err != nil {
				return fmt.Errorf("record wallet idempotency migration: %w", err)
			}
		}

		applied, err = migrationApplied(tx, settlementAndLedgerVersion)
		if err != nil {
			return err
		}
		if applied {
			return nil
		}

		var duplicateReservations bool
		if err := tx.Raw(`
			SELECT EXISTS (
				SELECT 1 FROM wallet_transactions
				WHERE type = 'RESERVE' AND order_id IS NOT NULL
				GROUP BY wallet_id, order_id HAVING COUNT(*) > 1
			)
		`).Scan(&duplicateReservations).Error; err != nil {
			return fmt.Errorf("check duplicate order reservations: %w", err)
		}
		if duplicateReservations {
			return fmt.Errorf("cannot apply wallet migration %d: orders have multiple reservation rows", settlementAndLedgerVersion)
		}

		migrationV3, err := files.ReadFile("003_settlement_and_immutable_ledger.sql")
		if err != nil {
			return fmt.Errorf("read settlement migration: %w", err)
		}
		if err := tx.Exec(string(migrationV3)).Error; err != nil {
			return fmt.Errorf("apply settlement migration: %w", err)
		}
		if err := recordMigration(tx, settlementAndLedgerVersion); err != nil {
			return fmt.Errorf("record settlement migration: %w", err)
		}

		return nil
	})
}

const walletMigrationLockID = 0x54524357414c4c

func migrationApplied(tx *gorm.DB, version int) (bool, error) {
	var applied bool
	if err := tx.Raw(
		"SELECT EXISTS (SELECT 1 FROM wallet_schema_migrations WHERE version = ?)",
		version,
	).Scan(&applied).Error; err != nil {
		return false, fmt.Errorf("check wallet schema version %d: %w", version, err)
	}
	return applied, nil
}

func recordMigration(tx *gorm.DB, version int) error {
	return tx.Exec(
		"INSERT INTO wallet_schema_migrations (version) VALUES (?)",
		version,
	).Error
}

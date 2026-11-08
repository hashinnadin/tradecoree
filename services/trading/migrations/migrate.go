package migrations

import (
	"embed"
	"fmt"

	"gorm.io/gorm"
)

//go:embed *.sql
var files embed.FS

const initialSchemaVersion = 1

// Apply installs Trading Service schema migrations that have not been applied.
func Apply(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", int64(tradingMigrationLockID)).Error; err != nil {
			return fmt.Errorf("lock trading migrations: %w", err)
		}

		if err := tx.Exec(`
			CREATE TABLE IF NOT EXISTS trading_schema_migrations (
				version INTEGER PRIMARY KEY,
				applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			)
		`).Error; err != nil {
			return fmt.Errorf("create trading migration table: %w", err)
		}

		applied, err := migrationApplied(tx, initialSchemaVersion)
		if err != nil {
			return err
		}
		if applied {
			return nil
		}

		schema, err := files.ReadFile("001_create_trading_tables.sql")
		if err != nil {
			return fmt.Errorf("read initial trading schema: %w", err)
		}
		if err := tx.Exec(string(schema)).Error; err != nil {
			return fmt.Errorf("apply initial trading schema: %w", err)
		}
		if err := tx.Exec(
			"INSERT INTO trading_schema_migrations (version) VALUES (?)",
			initialSchemaVersion,
		).Error; err != nil {
			return fmt.Errorf("record initial trading schema: %w", err)
		}

		return nil
	})
}

const tradingMigrationLockID = 0x54524354524144

func migrationApplied(tx *gorm.DB, version int) (bool, error) {
	var applied bool
	if err := tx.Raw(
		"SELECT EXISTS (SELECT 1 FROM trading_schema_migrations WHERE version = ?)",
		version,
	).Scan(&applied).Error; err != nil {
		return false, fmt.Errorf("check trading schema version %d: %w", version, err)
	}

	return applied, nil
}

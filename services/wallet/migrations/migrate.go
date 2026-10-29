package migrations

import (
	"embed"
	"fmt"

	"gorm.io/gorm"
)

//go:embed 001_create_wallet_tables.sql
var files embed.FS

const initialSchemaVersion = 1

// Apply installs any wallet schema migrations that have not been applied.
func Apply(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`
			CREATE TABLE IF NOT EXISTS wallet_schema_migrations (
				version INTEGER PRIMARY KEY,
				applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			)
		`).Error; err != nil {
			return fmt.Errorf("create wallet migration table: %w", err)
		}

		var applied bool
		if err := tx.Raw(
			"SELECT EXISTS (SELECT 1 FROM wallet_schema_migrations WHERE version = ?)",
			initialSchemaVersion,
		).Scan(&applied).Error; err != nil {
			return fmt.Errorf("check wallet schema version: %w", err)
		}
		if applied {
			return nil
		}

		schema, err := files.ReadFile("001_create_wallet_tables.sql")
		if err != nil {
			return fmt.Errorf("read initial wallet schema: %w", err)
		}
		if err := tx.Exec(string(schema)).Error; err != nil {
			return fmt.Errorf("apply initial wallet schema: %w", err)
		}
		if err := tx.Exec(
			"INSERT INTO wallet_schema_migrations (version) VALUES (?)",
			initialSchemaVersion,
		).Error; err != nil {
			return fmt.Errorf("record initial wallet schema: %w", err)
		}

		return nil
	})
}

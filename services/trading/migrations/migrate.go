package migrations

import (
	"embed"
	"fmt"
	"io/fs"

	"gorm.io/gorm"
)

//go:embed *.sql
var files embed.FS

const latestSchemaVersion = 6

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

		for version := 1; version <= latestSchemaVersion; version++ {
			applied, err := migrationApplied(tx, version)
			if err != nil {
				return err
			}
			if applied {
				continue
			}

			name := fmt.Sprintf("%03d_*.sql", version)
			matches, err := fs.Glob(files, name)
			if err != nil || len(matches) != 1 {
				return fmt.Errorf("find trading migration %d: expected one embedded SQL file, found %d", version, len(matches))
			}
			schema, err := files.ReadFile(matches[0])
			if err != nil {
				return fmt.Errorf("read trading migration %d: %w", version, err)
			}
			if err := tx.Exec(string(schema)).Error; err != nil {
				return fmt.Errorf("apply trading migration %d: %w", version, err)
			}
			if err := tx.Exec(
				"INSERT INTO trading_schema_migrations (version) VALUES (?)",
				version,
			).Error; err != nil {
				return fmt.Errorf("record trading migration %d: %w", version, err)
			}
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

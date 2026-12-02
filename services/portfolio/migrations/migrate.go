package migrations

import (
	"embed"
	"fmt"
	"io/fs"

	"gorm.io/gorm"
)

//go:embed *.sql
var files embed.FS

const latestSchemaVersion = 1

func Apply(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", int64(portfolioMigrationLockID)).Error; err != nil {
			return fmt.Errorf("lock Portfolio migrations: %w", err)
		}
		if err := tx.Exec(`
			CREATE TABLE IF NOT EXISTS portfolio_schema_migrations (
				version INTEGER PRIMARY KEY,
				applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			)
		`).Error; err != nil {
			return fmt.Errorf("create Portfolio migration table: %w", err)
		}

		for version := 1; version <= latestSchemaVersion; version++ {
			var applied bool
			if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM portfolio_schema_migrations WHERE version = ?)", version).Scan(&applied).Error; err != nil {
				return fmt.Errorf("check Portfolio schema version %d: %w", version, err)
			}
			if applied {
				continue
			}
			matches, err := fs.Glob(files, fmt.Sprintf("%03d_*.sql", version))
			if err != nil || len(matches) != 1 {
				return fmt.Errorf("find Portfolio migration %d: expected one embedded SQL file, found %d", version, len(matches))
			}
			migration, err := files.ReadFile(matches[0])
			if err != nil {
				return fmt.Errorf("read Portfolio migration %d: %w", version, err)
			}
			if err := tx.Exec(string(migration)).Error; err != nil {
				return fmt.Errorf("apply Portfolio migration %d: %w", version, err)
			}
			if err := tx.Exec("INSERT INTO portfolio_schema_migrations (version) VALUES (?)", version).Error; err != nil {
				return fmt.Errorf("record Portfolio migration %d: %w", version, err)
			}
		}
		return nil
	})
}

const portfolioMigrationLockID = 0x545243504f5254

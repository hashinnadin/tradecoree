package migrations

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/internal/matching/partition"
	"gorm.io/gorm"
)

//go:embed *.sql
var files embed.FS

const latestSchemaVersion = 9

const matchingCommandPartitionMigrationVersion = 9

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
			if version == matchingCommandPartitionMigrationVersion {
				if err := backfillMatchingCommandPartitions(tx); err != nil {
					return fmt.Errorf("backfill matching command partitions: %w", err)
				}
				if err := tx.Exec("ALTER TABLE matching_commands ALTER COLUMN partition_id SET NOT NULL").Error; err != nil {
					return fmt.Errorf("require matching command partition IDs: %w", err)
				}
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

// backfillMatchingCommandPartitions uses the same Go Mapper as runtime command
// creation so existing commands are assigned exactly as new commands will be.
func backfillMatchingCommandPartitions(tx *gorm.DB) error {
	mapper := partition.NewDefaultMapper()
	const batchSize = 500
	var cursor uuid.UUID
	hasCursor := false
	for {
		var commands []struct {
			ID     uuid.UUID
			Symbol string
		}
		query := tx.Table("matching_commands").Select("id", "symbol").Where("partition_id IS NULL")
		if hasCursor {
			query = query.Where("id > ?", cursor)
		}
		if err := query.Order("id ASC").Limit(batchSize).Find(&commands).Error; err != nil {
			return fmt.Errorf("load matching command backfill batch: %w", err)
		}
		if len(commands) == 0 {
			return nil
		}

		var values strings.Builder
		values.WriteString(`UPDATE matching_commands AS command
			SET partition_id = backfill.partition_id
			FROM (VALUES `)
		args := make([]interface{}, 0, len(commands)*2)
		for i, command := range commands {
			if i > 0 {
				values.WriteByte(',')
			}
			partitionID, err := mapper.PartitionID(command.Symbol)
			if err != nil {
				return fmt.Errorf("map matching command %s symbol: %w", command.ID, err)
			}
			values.WriteString("(?, ?)")
			args = append(args, command.ID, partitionID)
			cursor = command.ID
			hasCursor = true
		}
		values.WriteString(`) AS backfill(id, partition_id)
			WHERE command.id = backfill.id AND command.partition_id IS NULL`)
		result := tx.Exec(values.String(), args...)
		if result.Error != nil {
			return fmt.Errorf("update matching command partition batch: %w", result.Error)
		}
		if result.RowsAffected != int64(len(commands)) {
			return fmt.Errorf("matching command partition batch updated %d rows, want %d", result.RowsAffected, len(commands))
		}
	}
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

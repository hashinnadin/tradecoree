package migrations

import (
	"database/sql"
	"testing"

	"github.com/hashinnadin/TradeCore/services/portfolio/infrastructure/config"
	"github.com/joho/godotenv"
)

func TestApplyConfiguredPortfolioMigrations(t *testing.T) {
	if err := godotenv.Load("../../../../../.env.portfolio"); err != nil {
		t.Skip(".env.portfolio is unavailable; skipping configured database migration check")
	}
	databaseConfig, err := config.LoadDatabaseConfig()
	if err != nil {
		t.Skip("Portfolio database environment is incomplete; skipping configured database migration check")
	}
	if databaseConfig.Name != "tradecore_portfolio" {
		t.Fatalf("refusing migration check against unexpected database name %q", databaseConfig.Name)
	}

	db, err := config.ConnectDatabase()
	if err != nil {
		t.Fatal("could not connect to the configured Portfolio database")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal("could not obtain the configured Portfolio SQL connection")
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := Apply(db); err != nil {
		t.Fatalf("Portfolio migrations failed: %v", err)
	}

	for _, table := range []string{"holdings", "share_reservations", "holdings_ledger"} {
		var found sql.NullString
		if err := db.Raw("SELECT to_regclass(?)", table).Scan(&found).Error; err != nil {
			t.Fatalf("could not verify Portfolio table %s", table)
		}
		if !found.Valid {
			t.Errorf("expected Portfolio table %s to exist", table)
		}
	}
	var applied bool
	if err := db.Raw("SELECT EXISTS (SELECT 1 FROM portfolio_schema_migrations WHERE version = ?)", 2).Scan(&applied).Error; err != nil {
		t.Fatal("could not verify Portfolio migration version")
	}
	if !applied {
		t.Fatal("Portfolio schema migration version 2 is not recorded")
	}
}

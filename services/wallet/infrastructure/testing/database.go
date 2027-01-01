package testing

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hashinnadin/TradeCore/services/wallet/infrastructure/postgres/migrations"
	"github.com/joho/godotenv"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func ConnectTestDatabase() (*gorm.DB, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("get working directory: %w", err)
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if err := godotenv.Load(filepath.Join(dir, ".env.wallet")); err != nil {
				return nil, fmt.Errorf("load wallet environment file: %w", err)
			}
			break
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, fmt.Errorf("could not find project root containing go.mod")
		}

		dir = parent
	}
	host := os.Getenv("WALLET_TEST_DB_HOST")
	port := os.Getenv("WALLET_TEST_DB_PORT")
	user := os.Getenv("WALLET_TEST_DB_USER")
	password := os.Getenv("WALLET_TEST_DB_PASSWORD")
	dbname := os.Getenv("WALLET_TEST_DB_NAME")
	sslmode := os.Getenv("WALLET_TEST_DB_SSLMODE")

	if host == "" || port == "" || user == "" ||
		password == "" || dbname != "tradecore_wallet_test" {
		return nil, fmt.Errorf("test database configuration is incomplete or unsafe")
	}

	if sslmode == "" {
		sslmode = "disable"
	}

	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		host, port, user, password, dbname, sslmode,
	)

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("connect to wallet test database: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}

	if err := sqlDB.Ping(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping wallet test database: %w", err)
	}

	if err := migrations.Apply(db); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("migrate wallet test database: %w", err)
	}

	return db, nil
}

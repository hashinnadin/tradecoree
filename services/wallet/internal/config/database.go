package config

import (
	"fmt"
	"os"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func ConnectDatabase() (*gorm.DB, error) {
	host := os.Getenv("WALLET_DB_HOST")
	port := os.Getenv("WALLET_DB_PORT")
	user := os.Getenv("WALLET_DB_USER")
	password := os.Getenv("WALLET_DB_PASSWORD")
	dbname := os.Getenv("WALLET_DB_NAME")
	sslmode := os.Getenv("WALLET_DB_SSLMODE")

	if host == "" || port == "" || user == "" ||
		password == "" || dbname == "" {
		return nil, fmt.Errorf("wallet database environment variables are missing")
	}

	if sslmode == "" {
		sslmode = "disable"
	}

	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		host,
		port,
		user,
		password,
		dbname,
		sslmode,
	)

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("connect to wallet database: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get wallet SQL connection: %w", err)
	}

	if err := sqlDB.Ping(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping wallet database: %w", err)
	}

	return db, nil
}

package config

import (
	"fmt"
	"net/url"
	"os"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type DatabaseConfig struct {
	Host     string
	Port     string
	User     string
	Password string
	Name     string
	SSLMode  string
}

func LoadDatabaseConfig() (DatabaseConfig, error) {
	config := DatabaseConfig{
		Host:     os.Getenv("PORTFOLIO_DB_HOST"),
		Port:     os.Getenv("PORTFOLIO_DB_PORT"),
		User:     os.Getenv("PORTFOLIO_DB_USER"),
		Password: os.Getenv("PORTFOLIO_DB_PASSWORD"),
		Name:     os.Getenv("PORTFOLIO_DB_NAME"),
		SSLMode:  os.Getenv("PORTFOLIO_DB_SSLMODE"),
	}
	if config.Host == "" || config.Port == "" || config.User == "" || config.Password == "" || config.Name == "" {
		return DatabaseConfig{}, fmt.Errorf("Portfolio database environment variables are missing")
	}
	if config.SSLMode == "" {
		config.SSLMode = "disable"
	}
	return config, nil
}

func ConnectDatabase() (*gorm.DB, error) {
	config, err := LoadDatabaseConfig()
	if err != nil {
		return nil, err
	}
	databaseURL := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(config.User, config.Password),
		Host:   config.Host + ":" + config.Port,
		Path:   "/" + config.Name,
	}
	query := databaseURL.Query()
	query.Set("sslmode", config.SSLMode)
	databaseURL.RawQuery = query.Encode()

	db, err := gorm.Open(postgres.Open(databaseURL.String()), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("connect to Portfolio database: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get Portfolio SQL connection: %w", err)
	}
	if err := sqlDB.Ping(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping Portfolio database: %w", err)
	}
	return db, nil
}

package config

import "testing"

func TestLoadDatabaseConfigRequiresConnectionSettings(t *testing.T) {
	for _, name := range []string{
		"PORTFOLIO_DB_HOST", "PORTFOLIO_DB_PORT", "PORTFOLIO_DB_USER",
		"PORTFOLIO_DB_PASSWORD", "PORTFOLIO_DB_NAME",
	} {
		t.Setenv(name, "")
	}
	if _, err := LoadDatabaseConfig(); err == nil {
		t.Fatal("expected missing database settings to fail")
	}
}

func TestLoadDatabaseConfigUsesPortfolioEnvironment(t *testing.T) {
	t.Setenv("PORTFOLIO_DB_HOST", "db-host")
	t.Setenv("PORTFOLIO_DB_PORT", "5432")
	t.Setenv("PORTFOLIO_DB_USER", "portfolio-user")
	t.Setenv("PORTFOLIO_DB_PASSWORD", "test-password")
	t.Setenv("PORTFOLIO_DB_NAME", "tradecore_portfolio")
	t.Setenv("PORTFOLIO_DB_SSLMODE", "")

	config, err := LoadDatabaseConfig()
	if err != nil {
		t.Fatalf("load database config: %v", err)
	}
	if config.Host != "db-host" || config.Name != "tradecore_portfolio" || config.SSLMode != "disable" {
		t.Fatalf("unexpected database config: %+v", config)
	}
}

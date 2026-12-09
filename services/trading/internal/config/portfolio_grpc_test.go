package config

import (
	"crypto/x509"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadPortfolioGRPCConfigLoadsDedicatedMTLSIdentity(t *testing.T) {
	dir := t.TempDir()
	ca, caKey := createTradingTestCA(t, dir)
	createTradingTestIdentity(t, dir, "portfolio-client", "trading-service", ca, caKey, x509.ExtKeyUsageClientAuth)
	createTradingTestIdentity(t, dir, "portfolio-server", "portfolio-service", ca, caKey, x509.ExtKeyUsageServerAuth)
	t.Setenv("TRADING_PORTFOLIO_GRPC_ADDRESS", "portfolio.internal:50054")
	t.Setenv("TRADING_PORTFOLIO_TLS_CLIENT_CERT_FILE", filepath.Join(dir, "portfolio-client.crt"))
	t.Setenv("TRADING_PORTFOLIO_TLS_CLIENT_KEY_FILE", filepath.Join(dir, "portfolio-client.key"))
	t.Setenv("TRADING_PORTFOLIO_TLS_SERVER_CA_FILE", filepath.Join(dir, "ca.crt"))
	t.Setenv("TRADING_PORTFOLIO_TLS_SERVER_NAME", "portfolio-service")
	t.Setenv("TRADING_PORTFOLIO_RPC_TIMEOUT_SECONDS", "4")
	t.Setenv("TRADING_PORTFOLIO_OPERATION_LEASE_SECONDS", "20")
	cfg, err := LoadPortfolioGRPCConfig()
	if err != nil {
		t.Fatalf("LoadPortfolioGRPCConfig() error = %v", err)
	}
	if cfg.Address != "portfolio.internal:50054" || cfg.Timeout != 4*time.Second || cfg.Lease != 20*time.Second {
		t.Fatalf("config = %+v", cfg)
	}
	if cfg.TLS.ServerName != "portfolio-service" || len(cfg.TLS.Certificates) != 1 || cfg.TLS.RootCAs == nil {
		t.Fatalf("TLS config = %+v", cfg.TLS)
	}
}

func TestLoadPortfolioGRPCConfigRequiresTLSAndLongerLease(t *testing.T) {
	for _, name := range []string{"TRADING_PORTFOLIO_TLS_CLIENT_CERT_FILE", "TRADING_PORTFOLIO_TLS_CLIENT_KEY_FILE", "TRADING_PORTFOLIO_TLS_SERVER_CA_FILE", "TRADING_PORTFOLIO_TLS_SERVER_NAME"} {
		t.Setenv(name, "")
	}
	if _, err := LoadPortfolioGRPCConfig(); err == nil {
		t.Fatal("expected missing TLS config to fail")
	}

	t.Setenv("TRADING_PORTFOLIO_TLS_CLIENT_CERT_FILE", "missing.crt")
	t.Setenv("TRADING_PORTFOLIO_TLS_CLIENT_KEY_FILE", "missing.key")
	t.Setenv("TRADING_PORTFOLIO_TLS_SERVER_CA_FILE", "missing-ca.crt")
	t.Setenv("TRADING_PORTFOLIO_TLS_SERVER_NAME", "portfolio-service")
	t.Setenv("TRADING_PORTFOLIO_RPC_TIMEOUT_SECONDS", "5")
	t.Setenv("TRADING_PORTFOLIO_OPERATION_LEASE_SECONDS", "5")
	if _, err := LoadPortfolioGRPCConfig(); err == nil {
		t.Fatal("expected lease no longer than timeout to fail before loading files")
	}
}

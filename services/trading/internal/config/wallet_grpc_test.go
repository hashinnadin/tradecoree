package config

import (
	"crypto/x509"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadWalletGRPCConfigLoadsMTLSIdentity(t *testing.T) {
	dir := t.TempDir()
	ca, caKey := createTradingTestCA(t, dir)
	createTradingTestIdentity(t, dir, "wallet-client", "trading-service", ca, caKey, x509.ExtKeyUsageClientAuth)
	createTradingTestIdentity(t, dir, "wallet-server", "wallet", ca, caKey, x509.ExtKeyUsageServerAuth)
	t.Setenv("TRADING_WALLET_GRPC_ADDRESS", "wallet.internal:50052")
	t.Setenv("TRADING_WALLET_TLS_CLIENT_CERT_FILE", filepath.Join(dir, "wallet-client.crt"))
	t.Setenv("TRADING_WALLET_TLS_CLIENT_KEY_FILE", filepath.Join(dir, "wallet-client.key"))
	t.Setenv("TRADING_WALLET_TLS_SERVER_CA_FILE", filepath.Join(dir, "ca.crt"))
	t.Setenv("TRADING_WALLET_TLS_SERVER_NAME", "wallet")
	t.Setenv("TRADING_WALLET_RPC_TIMEOUT_SECONDS", "4")
	t.Setenv("TRADING_WALLET_OPERATION_LEASE_SECONDS", "20")

	cfg, err := LoadWalletGRPCConfig()
	if err != nil {
		t.Fatalf("LoadWalletGRPCConfig() error = %v", err)
	}
	if cfg.Address != "wallet.internal:50052" || cfg.Timeout != 4*time.Second || cfg.Lease != 20*time.Second {
		t.Fatalf("loaded Wallet client settings = %+v", cfg)
	}
	if cfg.TLS.ServerName != "wallet" || cfg.TLS.MinVersion == 0 || len(cfg.TLS.Certificates) != 1 || cfg.TLS.RootCAs == nil {
		t.Fatalf("loaded Wallet TLS settings = %+v", cfg.TLS)
	}
}

func TestLoadWalletGRPCConfigRejectsInvalidLease(t *testing.T) {
	t.Setenv("TRADING_WALLET_TLS_CLIENT_CERT_FILE", "missing.crt")
	t.Setenv("TRADING_WALLET_TLS_CLIENT_KEY_FILE", "missing.key")
	t.Setenv("TRADING_WALLET_TLS_SERVER_CA_FILE", "missing-ca.crt")
	t.Setenv("TRADING_WALLET_TLS_SERVER_NAME", "wallet")
	t.Setenv("TRADING_WALLET_RPC_TIMEOUT_SECONDS", "5")
	t.Setenv("TRADING_WALLET_OPERATION_LEASE_SECONDS", "5")
	if _, err := LoadWalletGRPCConfig(); err == nil {
		t.Fatal("expected a lease no longer than the RPC timeout to be rejected")
	}
}

func TestLoadWalletGRPCConfigRequiresTLSConfiguration(t *testing.T) {
	for _, key := range []string{
		"TRADING_WALLET_TLS_CLIENT_CERT_FILE", "TRADING_WALLET_TLS_CLIENT_KEY_FILE",
		"TRADING_WALLET_TLS_SERVER_CA_FILE", "TRADING_WALLET_TLS_SERVER_NAME",
	} {
		t.Setenv(key, "")
	}
	if _, err := LoadWalletGRPCConfig(); err == nil {
		t.Fatal("expected missing Wallet mTLS configuration to fail")
	}
}

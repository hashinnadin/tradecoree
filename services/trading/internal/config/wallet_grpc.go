package config

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type WalletGRPCConfig struct {
	Address string
	TLS     *tls.Config
	Timeout time.Duration
	Lease   time.Duration
}

// LoadWalletGRPCConfig loads the Trading client's mTLS identity and Wallet
// server trust roots. A lease longer than the RPC timeout prevents ordinary
// RPCs from being reclaimed while still in flight.
func LoadWalletGRPCConfig() (WalletGRPCConfig, error) {
	cfg := WalletGRPCConfig{
		Address: os.Getenv("TRADING_WALLET_GRPC_ADDRESS"),
		Timeout: 5 * time.Second,
		Lease:   30 * time.Second,
	}
	if cfg.Address == "" {
		cfg.Address = "localhost:50052"
	}
	if value := os.Getenv("TRADING_WALLET_RPC_TIMEOUT_SECONDS"); value != "" {
		seconds, err := strconv.Atoi(value)
		if err != nil || seconds <= 0 {
			return WalletGRPCConfig{}, fmt.Errorf("TRADING_WALLET_RPC_TIMEOUT_SECONDS must be a positive integer")
		}
		cfg.Timeout = time.Duration(seconds) * time.Second
	}
	if value := os.Getenv("TRADING_WALLET_OPERATION_LEASE_SECONDS"); value != "" {
		seconds, err := strconv.Atoi(value)
		if err != nil || time.Duration(seconds)*time.Second <= cfg.Timeout {
			return WalletGRPCConfig{}, fmt.Errorf("TRADING_WALLET_OPERATION_LEASE_SECONDS must exceed the Wallet RPC timeout")
		}
		cfg.Lease = time.Duration(seconds) * time.Second
	}

	certPath := os.Getenv("TRADING_WALLET_TLS_CLIENT_CERT_FILE")
	keyPath := os.Getenv("TRADING_WALLET_TLS_CLIENT_KEY_FILE")
	caPath := os.Getenv("TRADING_WALLET_TLS_SERVER_CA_FILE")
	serverName := os.Getenv("TRADING_WALLET_TLS_SERVER_NAME")
	if certPath == "" || keyPath == "" || caPath == "" || serverName == "" {
		return WalletGRPCConfig{}, fmt.Errorf("Trading Wallet gRPC client certificate, key, server CA, and server name are required")
	}
	certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return WalletGRPCConfig{}, fmt.Errorf("load Trading Wallet client certificate: %w", err)
	}
	caBytes, err := os.ReadFile(caPath)
	if err != nil {
		return WalletGRPCConfig{}, fmt.Errorf("read Wallet server CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caBytes) {
		return WalletGRPCConfig{}, fmt.Errorf("Wallet server CA contains no valid certificates")
	}
	cfg.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
		RootCAs:      roots,
		ServerName:   strings.TrimSpace(serverName),
	}
	return cfg, nil
}

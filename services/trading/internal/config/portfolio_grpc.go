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

type PortfolioGRPCConfig struct {
	Address string
	TLS     *tls.Config
	Timeout time.Duration
	Lease   time.Duration
}

// LoadPortfolioGRPCConfig loads Trading's dedicated mTLS identity and the CA
// used to verify the Portfolio server.
func LoadPortfolioGRPCConfig() (PortfolioGRPCConfig, error) {
	cfg := PortfolioGRPCConfig{Address: os.Getenv("TRADING_PORTFOLIO_GRPC_ADDRESS"), Timeout: 5 * time.Second, Lease: 30 * time.Second}
	if cfg.Address == "" {
		cfg.Address = "localhost:50054"
	}
	if value := os.Getenv("TRADING_PORTFOLIO_RPC_TIMEOUT_SECONDS"); value != "" {
		seconds, err := strconv.Atoi(value)
		if err != nil {
			return PortfolioGRPCConfig{}, fmt.Errorf("TRADING_PORTFOLIO_RPC_TIMEOUT_SECONDS must be a positive integer")
		}
		cfg.Timeout = time.Duration(seconds) * time.Second
	}
	if value := os.Getenv("TRADING_PORTFOLIO_OPERATION_LEASE_SECONDS"); value != "" {
		seconds, err := strconv.Atoi(value)
		if err != nil || time.Duration(seconds)*time.Second <= cfg.Timeout {
			return PortfolioGRPCConfig{}, fmt.Errorf("TRADING_PORTFOLIO_OPERATION_LEASE_SECONDS must exceed the Portfolio RPC timeout")
		}
		cfg.Lease = time.Duration(seconds) * time.Second
	}
	certPath, keyPath := os.Getenv("TRADING_PORTFOLIO_TLS_CLIENT_CERT_FILE"), os.Getenv("TRADING_PORTFOLIO_TLS_CLIENT_KEY_FILE")
	caPath, serverName := os.Getenv("TRADING_PORTFOLIO_TLS_SERVER_CA_FILE"), strings.TrimSpace(os.Getenv("TRADING_PORTFOLIO_TLS_SERVER_NAME"))
	if certPath == "" || keyPath == "" || caPath == "" || serverName == "" {
		return PortfolioGRPCConfig{}, fmt.Errorf("Trading Portfolio gRPC client certificate, key, server CA, and server name are required")
	}
	certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return PortfolioGRPCConfig{}, fmt.Errorf("load Trading Portfolio client certificate: %w", err)
	}
	caBytes, err := os.ReadFile(caPath)
	if err != nil {
		return PortfolioGRPCConfig{}, fmt.Errorf("read Portfolio server CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caBytes) {
		return PortfolioGRPCConfig{}, fmt.Errorf("Portfolio server CA contains no valid certificates")
	}
	cfg.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}, RootCAs: roots, ServerName: serverName}
	return cfg, nil
}

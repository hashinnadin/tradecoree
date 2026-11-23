package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"time"

	tradingv1 "github.com/hashinnadin/TradeCore/services/trading/gen/trading/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

const (
	defaultTradingAddress     = "localhost:50053"
	defaultTradingDialTimeout = 3 * time.Second
	defaultTradingRPCTimeout  = 5 * time.Second
)

// TradingClientConfig contains the address, deadlines, and mTLS identities for
// the reusable Gateway-to-Trading connection.
type TradingClientConfig struct {
	Address        string
	DialTimeout    time.Duration
	RPCTimeout     time.Duration
	ClientCertFile string
	ClientKeyFile  string
	ServerCAFile   string
	ServerName     string
}

func LoadTradingClientConfig() (TradingClientConfig, error) {
	config := TradingClientConfig{
		Address:        os.Getenv("TRADING_GRPC_ADDRESS"),
		DialTimeout:    defaultTradingDialTimeout,
		RPCTimeout:     defaultTradingRPCTimeout,
		ClientCertFile: os.Getenv("TRADING_TLS_CERT_FILE"),
		ClientKeyFile:  os.Getenv("TRADING_TLS_KEY_FILE"),
		ServerCAFile:   os.Getenv("TRADING_TLS_CA_FILE"),
		ServerName:     os.Getenv("TRADING_TLS_SERVER_NAME"),
	}
	if config.Address == "" {
		config.Address = defaultTradingAddress
	}
	var err error
	if config.DialTimeout, err = configuredDuration("TRADING_GRPC_DIAL_TIMEOUT", config.DialTimeout); err != nil {
		return TradingClientConfig{}, err
	}
	if config.RPCTimeout, err = configuredDuration("TRADING_GRPC_RPC_TIMEOUT", config.RPCTimeout); err != nil {
		return TradingClientConfig{}, err
	}
	if config.ClientCertFile == "" || config.ClientKeyFile == "" || config.ServerCAFile == "" || config.ServerName == "" {
		return TradingClientConfig{}, fmt.Errorf("Trading gRPC client certificate, key, server CA, and server name are required")
	}
	return config, nil
}

func configuredDuration(name string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", name)
	}
	return duration, nil
}

// NewTradingClient creates one blocking connection for reuse by Gateway
// handlers. The caller owns and must close the returned connection.
func NewTradingClient() (tradingv1.TradingServiceClient, *grpc.ClientConn, TradingClientConfig, error) {
	config, err := LoadTradingClientConfig()
	if err != nil {
		return nil, nil, TradingClientConfig{}, err
	}
	client, connection, err := NewTradingClientWithConfig(config)
	if err != nil {
		return nil, nil, TradingClientConfig{}, err
	}
	return client, connection, config, nil
}

func NewTradingClientWithConfig(config TradingClientConfig) (tradingv1.TradingServiceClient, *grpc.ClientConn, error) {
	if config.Address == "" || config.DialTimeout <= 0 || config.RPCTimeout <= 0 ||
		config.ClientCertFile == "" || config.ClientKeyFile == "" || config.ServerCAFile == "" || config.ServerName == "" {
		return nil, nil, fmt.Errorf("Trading gRPC address, positive timeouts, and complete mTLS configuration are required")
	}
	transportCredentials, err := tradingTLSCredentials(config)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), config.DialTimeout)
	defer cancel()
	connection, err := grpc.DialContext(
		ctx,
		config.Address,
		grpc.WithTransportCredentials(transportCredentials),
		grpc.WithBlock(),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to Trading Service at %s: %w", config.Address, err)
	}
	return tradingv1.NewTradingServiceClient(connection), connection, nil
}

func tradingTLSCredentials(config TradingClientConfig) (credentials.TransportCredentials, error) {
	certificate, err := tls.LoadX509KeyPair(config.ClientCertFile, config.ClientKeyFile)
	if err != nil {
		return nil, fmt.Errorf("load Trading gRPC client certificate: %w", err)
	}

	caBytes, err := os.ReadFile(config.ServerCAFile)
	if err != nil {
		return nil, fmt.Errorf("read Trading gRPC server CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caBytes) {
		return nil, fmt.Errorf("Trading gRPC server CA file contains no valid certificates")
	}

	tlsConfig := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
		RootCAs:      roots,
		ServerName:   config.ServerName,
	}
	return credentials.NewTLS(tlsConfig), nil
}

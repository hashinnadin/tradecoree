package client

import (
	"context"
	"fmt"
	"os"
	"time"

	tradingv1 "github.com/hashinnadin/TradeCore/services/trading/gen/trading/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

const (
	defaultTradingAddress     = "localhost:50053"
	defaultTradingDialTimeout = 3 * time.Second
	defaultTradingRPCTimeout  = 5 * time.Second
)

// TradingClientConfig keeps transport timeouts explicit so TLS credentials can
// replace plaintext credentials without changing Gateway handlers.
type TradingClientConfig struct {
	Address     string
	DialTimeout time.Duration
	RPCTimeout  time.Duration
	Credentials credentials.TransportCredentials
}

func LoadTradingClientConfig() (TradingClientConfig, error) {
	config := TradingClientConfig{
		Address:     os.Getenv("TRADING_GRPC_ADDRESS"),
		DialTimeout: defaultTradingDialTimeout,
		RPCTimeout:  defaultTradingRPCTimeout,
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
	if config.Address == "" || config.DialTimeout <= 0 || config.RPCTimeout <= 0 {
		return nil, nil, fmt.Errorf("Trading gRPC address and positive timeouts are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), config.DialTimeout)
	defer cancel()
	transportCredentials := config.Credentials
	if transportCredentials == nil {
		transportCredentials = insecure.NewCredentials()
	}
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

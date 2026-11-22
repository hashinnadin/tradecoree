package client

import (
	"testing"
	"time"
)

func TestLoadTradingClientConfigDefaultsAndOverrides(t *testing.T) {
	t.Setenv("TRADING_GRPC_ADDRESS", "")
	t.Setenv("TRADING_GRPC_DIAL_TIMEOUT", "")
	t.Setenv("TRADING_GRPC_RPC_TIMEOUT", "")
	config, err := LoadTradingClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Address != "localhost:50053" || config.DialTimeout != 3*time.Second || config.RPCTimeout != 5*time.Second {
		t.Fatalf("default Trading client config = %+v", config)
	}
	t.Setenv("TRADING_GRPC_ADDRESS", "trading.internal:50053")
	t.Setenv("TRADING_GRPC_DIAL_TIMEOUT", "750ms")
	t.Setenv("TRADING_GRPC_RPC_TIMEOUT", "2s")
	config, err = LoadTradingClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Address != "trading.internal:50053" || config.DialTimeout != 750*time.Millisecond || config.RPCTimeout != 2*time.Second {
		t.Fatalf("overridden Trading client config = %+v", config)
	}
}

func TestLoadTradingClientConfigRejectsInvalidTimeout(t *testing.T) {
	t.Setenv("TRADING_GRPC_DIAL_TIMEOUT", "0s")
	if _, err := LoadTradingClientConfig(); err == nil {
		t.Fatal("expected non-positive dial timeout to be rejected")
	}
}

func TestNewTradingClientWithConfigReportsConnectionFailure(t *testing.T) {
	client, connection, err := NewTradingClientWithConfig(TradingClientConfig{
		Address: "127.0.0.1:1", DialTimeout: 100 * time.Millisecond, RPCTimeout: time.Second,
	})
	if err == nil {
		if connection != nil {
			_ = connection.Close()
		}
		t.Fatal("expected connection to unavailable Trading Service to fail")
	}
	if client != nil || connection != nil {
		t.Fatal("expected no client or connection after failed dial")
	}
}

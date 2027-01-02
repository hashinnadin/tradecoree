package service

import (
	"fmt"

	portfoliov1 "github.com/hashinnadin/TradeCore/services/portfolio/gen/portfolio/v1"
	"github.com/hashinnadin/TradeCore/services/trading/internal/config"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// DialWalletGRPC remains here until WalletGRPCConfig moves to infrastructure/config.
func DialWalletGRPC(cfg config.WalletGRPCConfig) (*grpc.ClientConn, walletv1.WalletServiceClient, error) {
	if cfg.TLS == nil || cfg.Address == "" {
		return nil, nil, fmt.Errorf("Wallet gRPC address and TLS configuration are required")
	}
	conn, err := grpc.NewClient(cfg.Address, grpc.WithTransportCredentials(credentials.NewTLS(cfg.TLS)))
	if err != nil {
		return nil, nil, fmt.Errorf("create Wallet gRPC client: %w", err)
	}
	return conn, walletv1.NewWalletServiceClient(conn), nil
}

// DialPortfolioGRPC remains here until PortfolioGRPCConfig moves to infrastructure/config.
func DialPortfolioGRPC(cfg config.PortfolioGRPCConfig) (*grpc.ClientConn, portfoliov1.PortfolioServiceClient, error) {
	if cfg.TLS == nil || cfg.Address == "" {
		return nil, nil, fmt.Errorf("Portfolio gRPC address and TLS configuration are required")
	}
	conn, err := grpc.NewClient(cfg.Address, grpc.WithTransportCredentials(credentials.NewTLS(cfg.TLS)))
	if err != nil {
		return nil, nil, fmt.Errorf("create Portfolio gRPC client: %w", err)
	}
	return conn, portfoliov1.NewPortfolioServiceClient(conn), nil
}

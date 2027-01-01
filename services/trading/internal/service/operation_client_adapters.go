package service

import (
	"context"
	"fmt"
	"strconv"

	portfoliov1 "github.com/hashinnadin/TradeCore/services/portfolio/gen/portfolio/v1"
	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/internal/config"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type walletGRPCOperationsClient interface {
	ReserveFunds(context.Context, *walletv1.ReserveFundsRequest, ...grpc.CallOption) (*walletv1.ReserveFundsResponse, error)
	ReleaseFunds(context.Context, *walletv1.ReleaseFundsRequest, ...grpc.CallOption) (*walletv1.ReleaseFundsResponse, error)
}

type portfolioGRPCOperationsClient interface {
	ReserveShares(context.Context, *portfoliov1.ReserveSharesRequest, ...grpc.CallOption) (*portfoliov1.ShareReservationResponse, error)
	ReleaseShares(context.Context, *portfoliov1.ReleaseSharesRequest, ...grpc.CallOption) (*portfoliov1.ShareReservationResponse, error)
}

// WalletClientAdapter keeps protobuf, metadata, and gRPC status handling out
// of the application worker while implementing its existing application port.
type WalletClientAdapter struct{ client walletGRPCOperationsClient }

func NewWalletClientAdapter(client walletGRPCOperationsClient) *WalletClientAdapter {
	return &WalletClientAdapter{client: client}
}

var _ out.WalletClient = (*WalletClientAdapter)(nil)

func (a *WalletClientAdapter) ReserveFunds(ctx context.Context, request out.WalletReservationRequest) error {
	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", request.UserID.String())
	_, err := a.client.ReserveFunds(ctx, &walletv1.ReserveFundsRequest{
		OrderId: request.OrderID.String(), Amount: formatINR(request.AmountPaise), IdempotencyKey: request.IdempotencyKey,
	})
	return classifyOperationClientError(err)
}

func (a *WalletClientAdapter) ReleaseFunds(ctx context.Context, request out.WalletReleaseRequest) error {
	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", request.UserID.String())
	_, err := a.client.ReleaseFunds(ctx, &walletv1.ReleaseFundsRequest{
		OrderId: request.OrderID.String(), Amount: formatINR(request.AmountPaise), IdempotencyKey: request.IdempotencyKey,
	})
	return classifyOperationClientError(err)
}

// PortfolioClientAdapter keeps protobuf, metadata, and gRPC status handling
// out of the application worker while implementing its existing application port.
type PortfolioClientAdapter struct{ client portfolioGRPCOperationsClient }

func NewPortfolioClientAdapter(client portfolioGRPCOperationsClient) *PortfolioClientAdapter {
	return &PortfolioClientAdapter{client: client}
}

var _ out.PortfolioClient = (*PortfolioClientAdapter)(nil)

func (a *PortfolioClientAdapter) ReserveShares(ctx context.Context, request out.PortfolioReservationRequest) error {
	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", request.UserID.String())
	_, err := a.client.ReserveShares(ctx, &portfoliov1.ReserveSharesRequest{
		OrderId: request.OrderID.String(), Symbol: request.Symbol, Quantity: request.Quantity, IdempotencyKey: request.IdempotencyKey,
	})
	return classifyOperationClientError(err)
}

func (a *PortfolioClientAdapter) ReleaseShares(ctx context.Context, request out.PortfolioReleaseRequest) error {
	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", request.UserID.String())
	_, err := a.client.ReleaseShares(ctx, &portfoliov1.ReleaseSharesRequest{
		OrderId: request.OrderID.String(), IdempotencyKey: request.IdempotencyKey,
	})
	return classifyOperationClientError(err)
}

func classifyOperationClientError(err error) error {
	if err == nil {
		return nil
	}
	code := status.Code(err)
	retryable := false
	switch code {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Aborted, codes.Internal, codes.Unknown:
		retryable = true
	}
	return &out.OperationClientError{Code: code.String(), Retryable: retryable, Cause: err}
}

func formatINR(paise int64) string {
	return strconv.FormatInt(paise/100, 10) + fmt.Sprintf(".%02d", paise%100)
}

// Dial functions remain here until the outbound gRPC clients move in Step 8.1.3.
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

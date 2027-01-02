package grpcclient

import (
	"context"
	"fmt"
	"strconv"

	portfoliov1 "github.com/hashinnadin/TradeCore/services/portfolio/gen/portfolio/v1"
	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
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

// WalletClient implements the application-owned WalletClient port.
type WalletClient struct{ client walletGRPCOperationsClient }

func NewWalletClient(client walletGRPCOperationsClient) *WalletClient {
	return &WalletClient{client: client}
}

var _ out.WalletClient = (*WalletClient)(nil)

func (a *WalletClient) ReserveFunds(ctx context.Context, request out.WalletReservationRequest) error {
	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", request.UserID.String())
	_, err := a.client.ReserveFunds(ctx, &walletv1.ReserveFundsRequest{
		OrderId: request.OrderID.String(), Amount: formatINR(request.AmountPaise), IdempotencyKey: request.IdempotencyKey,
	})
	return classifyOperationClientError(err)
}

func (a *WalletClient) ReleaseFunds(ctx context.Context, request out.WalletReleaseRequest) error {
	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", request.UserID.String())
	_, err := a.client.ReleaseFunds(ctx, &walletv1.ReleaseFundsRequest{
		OrderId: request.OrderID.String(), Amount: formatINR(request.AmountPaise), IdempotencyKey: request.IdempotencyKey,
	})
	return classifyOperationClientError(err)
}

// PortfolioClient implements the application-owned PortfolioClient port.
type PortfolioClient struct{ client portfolioGRPCOperationsClient }

func NewPortfolioClient(client portfolioGRPCOperationsClient) *PortfolioClient {
	return &PortfolioClient{client: client}
}

var _ out.PortfolioClient = (*PortfolioClient)(nil)

func (a *PortfolioClient) ReserveShares(ctx context.Context, request out.PortfolioReservationRequest) error {
	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", request.UserID.String())
	_, err := a.client.ReserveShares(ctx, &portfoliov1.ReserveSharesRequest{
		OrderId: request.OrderID.String(), Symbol: request.Symbol, Quantity: request.Quantity, IdempotencyKey: request.IdempotencyKey,
	})
	return classifyOperationClientError(err)
}

func (a *PortfolioClient) ReleaseShares(ctx context.Context, request out.PortfolioReleaseRequest) error {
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

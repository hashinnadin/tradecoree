package grpcclient

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	portfoliov1 "github.com/hashinnadin/TradeCore/services/portfolio/gen/portfolio/v1"
	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type walletGRPCClientFake struct {
	reserveReq             *walletv1.ReserveFundsRequest
	releaseReq             *walletv1.ReleaseFundsRequest
	reserveErr, releaseErr error
	userID                 string
}

func (c *walletGRPCClientFake) ReserveFunds(ctx context.Context, request *walletv1.ReserveFundsRequest, _ ...grpc.CallOption) (*walletv1.ReserveFundsResponse, error) {
	c.reserveReq = request
	c.userID = outgoingUserID(ctx)
	return &walletv1.ReserveFundsResponse{}, c.reserveErr
}
func (c *walletGRPCClientFake) ReleaseFunds(ctx context.Context, request *walletv1.ReleaseFundsRequest, _ ...grpc.CallOption) (*walletv1.ReleaseFundsResponse, error) {
	c.releaseReq = request
	c.userID = outgoingUserID(ctx)
	return &walletv1.ReleaseFundsResponse{}, c.releaseErr
}

type portfolioGRPCClientFake struct {
	reserveReq             *portfoliov1.ReserveSharesRequest
	releaseReq             *portfoliov1.ReleaseSharesRequest
	reserveErr, releaseErr error
	userID                 string
}

func (c *portfolioGRPCClientFake) ReserveShares(ctx context.Context, request *portfoliov1.ReserveSharesRequest, _ ...grpc.CallOption) (*portfoliov1.ShareReservationResponse, error) {
	c.reserveReq = request
	c.userID = outgoingUserID(ctx)
	return &portfoliov1.ShareReservationResponse{}, c.reserveErr
}
func (c *portfolioGRPCClientFake) ReleaseShares(ctx context.Context, request *portfoliov1.ReleaseSharesRequest, _ ...grpc.CallOption) (*portfoliov1.ShareReservationResponse, error) {
	c.releaseReq = request
	c.userID = outgoingUserID(ctx)
	return &portfoliov1.ShareReservationResponse{}, c.releaseErr
}

func TestWalletClientMapsRequestsMetadataAndAmount(t *testing.T) {
	userID, orderID := uuid.New(), uuid.New()
	client := &walletGRPCClientFake{}
	adapter := NewWalletClient(client)
	if err := adapter.ReserveFunds(context.Background(), out.WalletReservationRequest{UserID: userID, OrderID: orderID, AmountPaise: 12345, IdempotencyKey: "reserve-key"}); err != nil {
		t.Fatalf("ReserveFunds() error = %v", err)
	}
	if client.reserveReq == nil || client.reserveReq.OrderId != orderID.String() || client.reserveReq.Amount != "123.45" || client.reserveReq.IdempotencyKey != "reserve-key" || client.userID != userID.String() {
		t.Fatalf("Wallet reserve mapping = %+v, user-id=%q", client.reserveReq, client.userID)
	}
	if err := adapter.ReleaseFunds(context.Background(), out.WalletReleaseRequest{UserID: userID, OrderID: orderID, AmountPaise: 9, IdempotencyKey: "release-key"}); err != nil {
		t.Fatalf("ReleaseFunds() error = %v", err)
	}
	if client.releaseReq == nil || client.releaseReq.Amount != "0.09" || client.releaseReq.OrderId != orderID.String() || client.releaseReq.IdempotencyKey != "release-key" || client.userID != userID.String() {
		t.Fatalf("Wallet release mapping = %+v, user-id=%q", client.releaseReq, client.userID)
	}
}

func TestWalletClientClassifiesPermanentGRPCError(t *testing.T) {
	client := &walletGRPCClientFake{releaseErr: status.Error(codes.FailedPrecondition, "insufficient funds")}
	err := NewWalletClient(client).ReleaseFunds(context.Background(), out.WalletReleaseRequest{UserID: uuid.New(), OrderID: uuid.New()})
	assertClientError(t, err, codes.FailedPrecondition.String(), false)
}

func TestPortfolioClientMapsRequestsMetadataAndSuccessfulResponses(t *testing.T) {
	userID, orderID := uuid.New(), uuid.New()
	client := &portfolioGRPCClientFake{}
	adapter := NewPortfolioClient(client)
	if err := adapter.ReserveShares(context.Background(), out.PortfolioReservationRequest{UserID: userID, OrderID: orderID, Symbol: "INFY", Quantity: 7, IdempotencyKey: "reserve-key"}); err != nil {
		t.Fatalf("ReserveShares() error = %v", err)
	}
	if client.reserveReq == nil || client.reserveReq.OrderId != orderID.String() || client.reserveReq.Symbol != "INFY" || client.reserveReq.Quantity != 7 || client.reserveReq.IdempotencyKey != "reserve-key" || client.userID != userID.String() {
		t.Fatalf("Portfolio reserve mapping = %+v, user-id=%q", client.reserveReq, client.userID)
	}
	if err := adapter.ReleaseShares(context.Background(), out.PortfolioReleaseRequest{UserID: userID, OrderID: orderID, Symbol: "INFY", Quantity: 7, IdempotencyKey: "release-key"}); err != nil {
		t.Fatalf("ReleaseShares() error = %v", err)
	}
	if client.releaseReq == nil || client.releaseReq.OrderId != orderID.String() || client.releaseReq.IdempotencyKey != "release-key" || client.userID != userID.String() {
		t.Fatalf("Portfolio release mapping = %+v, user-id=%q", client.releaseReq, client.userID)
	}
}

func TestPortfolioClientClassifiesRetryableGRPCError(t *testing.T) {
	client := &portfolioGRPCClientFake{reserveErr: status.Error(codes.Unavailable, "offline")}
	err := NewPortfolioClient(client).ReserveShares(context.Background(), out.PortfolioReservationRequest{UserID: uuid.New(), OrderID: uuid.New()})
	assertClientError(t, err, codes.Unavailable.String(), true)
}

func TestClientClassifiesUnknownErrorsAsRetryable(t *testing.T) {
	cause := errors.New("unexpected transport failure")
	err := classifyOperationClientError(cause)
	assertClientError(t, err, codes.Unknown.String(), true)
	var operationErr *out.OperationClientError
	if !errors.As(err, &operationErr) || !errors.Is(err, cause) {
		t.Fatalf("wrapped unknown error = %v, cause identity was not preserved", err)
	}
}

func assertClientError(t *testing.T, err error, wantCode string, wantRetryable bool) {
	t.Helper()
	var operationErr *out.OperationClientError
	if !errors.As(err, &operationErr) {
		t.Fatalf("error %v is not an OperationClientError", err)
	}
	if operationErr.Code != wantCode || operationErr.Retryable != wantRetryable {
		t.Fatalf("operation error = %+v, want code=%s retryable=%v", operationErr, wantCode, wantRetryable)
	}
}

func outgoingUserID(ctx context.Context) string {
	md, ok := metadata.FromOutgoingContext(ctx)
	if !ok || len(md.Get("user-id")) != 1 {
		return ""
	}
	return md.Get("user-id")[0]
}

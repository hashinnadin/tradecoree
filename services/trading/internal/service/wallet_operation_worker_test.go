package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/internal/config"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type walletOperationStoreFake struct {
	called string
	code   string
	delay  time.Duration
	err    error
}

func (s *walletOperationStoreFake) ClaimNext(context.Context, time.Duration) (*model.WalletOperation, error) {
	return nil, errors.New("unexpected ClaimNext")
}
func (s *walletOperationStoreFake) Retry(_ context.Context, _ *model.WalletOperation, code string, delay time.Duration) error {
	s.called, s.code, s.delay = "retry", code, delay
	return s.err
}
func (s *walletOperationStoreFake) CompleteReservation(context.Context, *model.WalletOperation) error {
	s.called = "complete-reservation"
	return s.err
}
func (s *walletOperationStoreFake) FailReservation(_ context.Context, _ *model.WalletOperation, code, rejectCode string) error {
	s.called, s.code = "fail-reservation", code+":"+rejectCode
	return s.err
}
func (s *walletOperationStoreFake) CompleteRelease(context.Context, *model.WalletOperation) error {
	s.called = "complete-release"
	return s.err
}
func (s *walletOperationStoreFake) FailPermanently(_ context.Context, _ *model.WalletOperation, code string) error {
	s.called, s.code = "fail-permanently", code
	return s.err
}

type walletClientFake struct {
	reserveErr error
	releaseErr error
	reserve    *walletv1.ReserveFundsRequest
	userID     string
}

func (c *walletClientFake) ReserveFunds(ctx context.Context, req *walletv1.ReserveFundsRequest, _ ...grpc.CallOption) (*walletv1.ReserveFundsResponse, error) {
	c.reserve = req
	if md, ok := metadata.FromOutgoingContext(ctx); ok && len(md.Get("user-id")) == 1 {
		c.userID = md.Get("user-id")[0]
	}
	return &walletv1.ReserveFundsResponse{}, c.reserveErr
}
func (c *walletClientFake) ReleaseFunds(context.Context, *walletv1.ReleaseFundsRequest, ...grpc.CallOption) (*walletv1.ReleaseFundsResponse, error) {
	return &walletv1.ReleaseFundsResponse{}, c.releaseErr
}

func TestWalletOperationWorkerReservesWithUserIdentityAndExactINR(t *testing.T) {
	store := &walletOperationStoreFake{}
	client := &walletClientFake{}
	worker := NewWalletOperationWorker(store, client, config.WalletGRPCConfig{Timeout: time.Second, Lease: 2 * time.Second})
	operation := &model.WalletOperation{
		ID: uuid.New(), OrderID: uuid.New(), UserID: uuid.New(), Type: model.WalletOperationReserve,
		AmountPaise: 12345, IdempotencyKey: "reserve-key", ClaimToken: uuidPtr(uuid.New()),
	}
	if err := worker.processOne(context.Background(), operation); err != nil {
		t.Fatalf("processOne() error = %v", err)
	}
	if client.reserve == nil || client.reserve.Amount != "123.45" || client.reserve.IdempotencyKey != operation.IdempotencyKey {
		t.Fatalf("Wallet reserve request = %+v", client.reserve)
	}
	if client.userID != operation.UserID.String() {
		t.Fatalf("user-id metadata = %q, want %q", client.userID, operation.UserID)
	}
	if store.called != "complete-reservation" {
		t.Fatalf("repository action = %q, want completion", store.called)
	}
}

func TestWalletOperationWorkerRetriesTransientErrorsOnly(t *testing.T) {
	store := &walletOperationStoreFake{}
	client := &walletClientFake{reserveErr: status.Error(codes.Unavailable, "offline")}
	worker := NewWalletOperationWorker(store, client, config.WalletGRPCConfig{Timeout: time.Second, Lease: 2 * time.Second})
	operation := &model.WalletOperation{ID: uuid.New(), OrderID: uuid.New(), UserID: uuid.New(), Type: model.WalletOperationReserve, AmountPaise: 100, Attempts: 1, ClaimToken: uuidPtr(uuid.New())}
	if err := worker.processOne(context.Background(), operation); err != nil {
		t.Fatalf("processOne() error = %v", err)
	}
	if store.called != "retry" || store.code != codes.Unavailable.String() || store.delay != time.Second {
		t.Fatalf("retry action/code/delay = %q/%q/%s", store.called, store.code, store.delay)
	}

	store = &walletOperationStoreFake{}
	client = &walletClientFake{reserveErr: status.Error(codes.FailedPrecondition, "insufficient balance")}
	worker = NewWalletOperationWorker(store, client, config.WalletGRPCConfig{Timeout: time.Second, Lease: 2 * time.Second})
	if err := worker.processOne(context.Background(), operation); err != nil {
		t.Fatalf("permanent processOne() error = %v", err)
	}
	if store.called != "fail-reservation" || store.code != "FailedPrecondition:INSUFFICIENT_FUNDS" {
		t.Fatalf("permanent failure action/code = %q/%q", store.called, store.code)
	}
}

func TestWalletOperationWorkerLeavesClaimForLeaseRecoveryOnShutdown(t *testing.T) {
	store := &walletOperationStoreFake{}
	client := &walletClientFake{reserveErr: status.Error(codes.Canceled, "shutdown")}
	worker := NewWalletOperationWorker(store, client, config.WalletGRPCConfig{Timeout: time.Second, Lease: 2 * time.Second})
	operation := &model.WalletOperation{ID: uuid.New(), OrderID: uuid.New(), UserID: uuid.New(), Type: model.WalletOperationReserve, AmountPaise: 100, ClaimToken: uuidPtr(uuid.New())}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := worker.processOne(ctx, operation); !errors.Is(err, context.Canceled) {
		t.Fatalf("processOne() error = %v, want context.Canceled", err)
	}
	if store.called != "" {
		t.Fatalf("repository action = %q, want no state update after shutdown", store.called)
	}
}

func TestWalletRetryDelayCapsAndAmountFormatting(t *testing.T) {
	if got := walletRetryDelay(100); got != 256*time.Second {
		t.Fatalf("capped retry delay = %s, want 256s", got)
	}
	if got := formatINR(9); got != "0.09" {
		t.Fatalf("formatINR(9) = %q", got)
	}
	if got := formatINR(1000); got != "10.00" {
		t.Fatalf("formatINR(1000) = %q", got)
	}
}

func uuidPtr(value uuid.UUID) *uuid.UUID { return &value }

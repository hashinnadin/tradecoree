package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	portfoliov1 "github.com/hashinnadin/TradeCore/services/portfolio/gen/portfolio/v1"
	"github.com/hashinnadin/TradeCore/services/trading/internal/config"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type portfolioOperationStoreFake struct {
	action, code string
	delay        time.Duration
	err          error
}

func (*portfolioOperationStoreFake) ClaimNext(context.Context, time.Duration) (*model.PortfolioOperation, error) {
	return nil, errors.New("unexpected ClaimNext")
}
func (s *portfolioOperationStoreFake) Retry(_ context.Context, _ *model.PortfolioOperation, code string, delay time.Duration) error {
	s.action, s.code, s.delay = "retry", code, delay
	return s.err
}
func (s *portfolioOperationStoreFake) CompleteReservation(context.Context, *model.PortfolioOperation) error {
	s.action = "reserve-complete"
	return s.err
}
func (s *portfolioOperationStoreFake) FailReservation(_ context.Context, _ *model.PortfolioOperation, code, reject string) error {
	s.action, s.code = "reserve-failed", code+":"+reject
	return s.err
}
func (s *portfolioOperationStoreFake) CompleteRelease(context.Context, *model.PortfolioOperation) error {
	s.action = "release-complete"
	return s.err
}
func (s *portfolioOperationStoreFake) FailPermanently(_ context.Context, _ *model.PortfolioOperation, code string) error {
	s.action, s.code = "permanent", code
	return s.err
}

type portfolioClientFake struct {
	reserveErr, releaseErr error
	reserve                *portfoliov1.ReserveSharesRequest
	release                *portfoliov1.ReleaseSharesRequest
	userID                 string
}

func (c *portfolioClientFake) ReserveShares(ctx context.Context, req *portfoliov1.ReserveSharesRequest, _ ...grpc.CallOption) (*portfoliov1.ShareReservationResponse, error) {
	c.reserve = req
	if md, ok := metadata.FromOutgoingContext(ctx); ok && len(md.Get("user-id")) == 1 {
		c.userID = md.Get("user-id")[0]
	}
	return &portfoliov1.ShareReservationResponse{}, c.reserveErr
}
func (c *portfolioClientFake) ReleaseShares(ctx context.Context, req *portfoliov1.ReleaseSharesRequest, _ ...grpc.CallOption) (*portfoliov1.ShareReservationResponse, error) {
	c.release = req
	return &portfoliov1.ShareReservationResponse{}, c.releaseErr
}

func TestPortfolioOperationWorkerReservesAndReleasesShares(t *testing.T) {
	store, client := &portfolioOperationStoreFake{}, &portfolioClientFake{}
	worker := NewPortfolioOperationWorker(store, client, config.PortfolioGRPCConfig{Timeout: time.Second, Lease: 2 * time.Second})
	op := &model.PortfolioOperation{ID: uuid.New(), OrderID: uuid.New(), UserID: uuid.New(), Type: model.PortfolioOperationReserve, Symbol: "INFY", Quantity: 7, IdempotencyKey: "reserve-key", ClaimToken: uuidPtr(uuid.New())}
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatal(err)
	}
	if client.reserve == nil || client.reserve.Symbol != "INFY" || client.reserve.Quantity != 7 || client.reserve.IdempotencyKey != op.IdempotencyKey {
		t.Fatalf("reserve request = %+v", client.reserve)
	}
	if client.userID != op.UserID.String() || store.action != "reserve-complete" {
		t.Fatalf("user/action = %q/%q", client.userID, store.action)
	}
	op.Type = model.PortfolioOperationRelease
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatal(err)
	}
	if client.release == nil || client.release.OrderId != op.OrderID.String() || store.action != "release-complete" {
		t.Fatalf("release=%+v action=%q", client.release, store.action)
	}
}

func TestPortfolioOperationWorkerRetriesTransientAndRejectsPermanent(t *testing.T) {
	store, client := &portfolioOperationStoreFake{}, &portfolioClientFake{reserveErr: status.Error(codes.Unavailable, "unavailable")}
	worker := NewPortfolioOperationWorker(store, client, config.PortfolioGRPCConfig{Timeout: time.Second, Lease: 2 * time.Second})
	op := &model.PortfolioOperation{ID: uuid.New(), OrderID: uuid.New(), UserID: uuid.New(), Type: model.PortfolioOperationReserve, Attempts: 2, ClaimToken: uuidPtr(uuid.New())}
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatal(err)
	}
	if store.action != "retry" || store.delay != 2*time.Second {
		t.Fatalf("retry action/delay = %s/%s", store.action, store.delay)
	}
	store = &portfolioOperationStoreFake{}
	client = &portfolioClientFake{reserveErr: status.Error(codes.FailedPrecondition, "insufficient shares")}
	worker = NewPortfolioOperationWorker(store, client, config.PortfolioGRPCConfig{Timeout: time.Second, Lease: 2 * time.Second})
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatal(err)
	}
	if store.action != "reserve-failed" || store.code != "FailedPrecondition:INSUFFICIENT_SHARES" {
		t.Fatalf("permanent result=%s/%s", store.action, store.code)
	}
}

func TestPortfolioOperationWorkerPropagatesPersistenceFailure(t *testing.T) {
	store := &portfolioOperationStoreFake{err: errors.New("database unavailable")}
	worker := NewPortfolioOperationWorker(store, &portfolioClientFake{}, config.PortfolioGRPCConfig{Timeout: time.Second, Lease: 2 * time.Second})
	op := &model.PortfolioOperation{ID: uuid.New(), OrderID: uuid.New(), UserID: uuid.New(), Type: model.PortfolioOperationReserve, ClaimToken: uuidPtr(uuid.New())}
	if err := worker.processOne(context.Background(), op); err == nil {
		t.Fatal("expected persistence failure")
	}
}

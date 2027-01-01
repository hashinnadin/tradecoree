package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

type walletStoreFake struct {
	action, code string
	delay        time.Duration
	err          error
	claimed      *domain.WalletOperation
	completed    *domain.WalletOperation
}

func (s *walletStoreFake) ClaimNext(context.Context, time.Duration) (*domain.WalletOperation, error) {
	return s.claimed, s.err
}
func (s *walletStoreFake) Retry(_ context.Context, op *domain.WalletOperation, code string, delay time.Duration) error {
	s.action, s.code, s.delay, s.completed = "retry", code, delay, op
	return s.err
}
func (s *walletStoreFake) CompleteReservation(_ context.Context, op *domain.WalletOperation) error {
	s.action, s.completed = "complete-reservation", op
	return s.err
}
func (s *walletStoreFake) FailReservation(_ context.Context, op *domain.WalletOperation, code, reject string) error {
	s.action, s.code, s.completed = "fail-reservation", code+":"+reject, op
	return s.err
}
func (s *walletStoreFake) CompleteRelease(_ context.Context, op *domain.WalletOperation) error {
	s.action, s.completed = "complete-release", op
	return s.err
}
func (s *walletStoreFake) FailPermanently(_ context.Context, op *domain.WalletOperation, code string) error {
	s.action, s.code, s.completed = "fail-permanently", code, op
	return s.err
}

type walletClientFake struct {
	reserve, release out.WalletReservationRequest
	reserveCalled    bool
	releaseCalled    bool
	reserveErr       error
	releaseErr       error
	deadline         bool
}

func (c *walletClientFake) ReserveFunds(ctx context.Context, req out.WalletReservationRequest) error {
	c.reserve, c.reserveCalled = req, true
	_, c.deadline = ctx.Deadline()
	return c.reserveErr
}
func (c *walletClientFake) ReleaseFunds(_ context.Context, req out.WalletReleaseRequest) error {
	c.release = out.WalletReservationRequest{UserID: req.UserID, OrderID: req.OrderID, AmountPaise: req.AmountPaise, IdempotencyKey: req.IdempotencyKey}
	c.releaseCalled = true
	return c.releaseErr
}

type portfolioStoreFake struct {
	action, code string
	delay        time.Duration
	err          error
	claimed      *domain.PortfolioOperation
	completed    *domain.PortfolioOperation
}

func (s *portfolioStoreFake) ClaimNext(context.Context, time.Duration) (*domain.PortfolioOperation, error) {
	return s.claimed, s.err
}
func (s *portfolioStoreFake) Retry(_ context.Context, op *domain.PortfolioOperation, code string, delay time.Duration) error {
	s.action, s.code, s.delay, s.completed = "retry", code, delay, op
	return s.err
}
func (s *portfolioStoreFake) CompleteReservation(_ context.Context, op *domain.PortfolioOperation) error {
	s.action, s.completed = "reserve-complete", op
	return s.err
}
func (s *portfolioStoreFake) FailReservation(_ context.Context, op *domain.PortfolioOperation, code, reject string) error {
	s.action, s.code, s.completed = "reserve-failed", code+":"+reject, op
	return s.err
}
func (s *portfolioStoreFake) CompleteRelease(_ context.Context, op *domain.PortfolioOperation) error {
	s.action, s.completed = "release-complete", op
	return s.err
}
func (s *portfolioStoreFake) FailPermanently(_ context.Context, op *domain.PortfolioOperation, code string) error {
	s.action, s.code, s.completed = "permanent", code, op
	return s.err
}

type portfolioClientFake struct {
	reserve                      out.PortfolioReservationRequest
	release                      out.PortfolioReleaseRequest
	reserveErr, releaseErr       error
	reserveCalled, releaseCalled bool
}

func (c *portfolioClientFake) ReserveShares(_ context.Context, req out.PortfolioReservationRequest) error {
	c.reserve, c.reserveCalled = req, true
	return c.reserveErr
}
func (c *portfolioClientFake) ReleaseShares(_ context.Context, req out.PortfolioReleaseRequest) error {
	c.release, c.releaseCalled = req, true
	return c.releaseErr
}

func TestWalletWorkerReservationAndReleaseUseApplicationPorts(t *testing.T) {
	store, client := &walletStoreFake{}, &walletClientFake{}
	worker := NewWalletOperationWorker(store, client, time.Second, 2*time.Second)
	op := &domain.WalletOperation{ID: uuid.New(), OrderID: uuid.New(), UserID: uuid.New(), Type: domain.WalletOperationReserve,
		AmountPaise: 12345, IdempotencyKey: "reserve-key", ClaimToken: uuidPointer(uuid.New())}
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatalf("reservation processOne() error = %v", err)
	}
	if !client.reserveCalled || client.reserve.AmountPaise != 12345 || client.reserve.OrderID != op.OrderID || client.reserve.UserID != op.UserID || client.reserve.IdempotencyKey != op.IdempotencyKey || !client.deadline {
		t.Fatalf("Wallet reserve request/deadline = %+v/%v", client.reserve, client.deadline)
	}
	if store.action != "complete-reservation" || store.completed != op {
		t.Fatalf("Wallet store completion = %q; op preserved=%v", store.action, store.completed == op)
	}

	op.Type = domain.WalletOperationRelease
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatalf("release processOne() error = %v", err)
	}
	if !client.releaseCalled || client.release.OrderID != op.OrderID || client.release.IdempotencyKey != op.IdempotencyKey || store.action != "complete-release" {
		t.Fatalf("Wallet release request/action = %+v/%q", client.release, store.action)
	}
}

func TestWalletWorkerRetriesTransientAndMarksPermanentFailures(t *testing.T) {
	store := &walletStoreFake{}
	client := &walletClientFake{reserveErr: &out.OperationClientError{Code: "Unavailable", Retryable: true, Cause: errors.New("offline")}}
	worker := NewWalletOperationWorker(store, client, time.Second, 2*time.Second)
	op := &domain.WalletOperation{ID: uuid.New(), OrderID: uuid.New(), UserID: uuid.New(), Type: domain.WalletOperationReserve, Attempts: 1, ClaimToken: uuidPointer(uuid.New())}
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatalf("transient processOne() error = %v", err)
	}
	if store.action != "retry" || store.code != "Unavailable" || store.delay != time.Second {
		t.Fatalf("retry action/code/delay = %q/%q/%s", store.action, store.code, store.delay)
	}

	store = &walletStoreFake{}
	client = &walletClientFake{reserveErr: &out.OperationClientError{Code: "FailedPrecondition", Cause: errors.New("insufficient balance")}}
	worker = NewWalletOperationWorker(store, client, time.Second, 2*time.Second)
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatalf("permanent processOne() error = %v", err)
	}
	if store.action != "fail-reservation" || store.code != "FailedPrecondition:INSUFFICIENT_FUNDS" {
		t.Fatalf("permanent failure action/code = %q/%q", store.action, store.code)
	}
}

func TestWalletWorkerPropagatesStoreFailureAndLeavesCancelledClaimLeased(t *testing.T) {
	storeErr := domain.ErrWalletOperationClaimLost
	store := &walletStoreFake{err: storeErr}
	worker := NewWalletOperationWorker(store, &walletClientFake{}, time.Second, 2*time.Second)
	op := &domain.WalletOperation{ID: uuid.New(), OrderID: uuid.New(), UserID: uuid.New(), Type: domain.WalletOperationReserve, ClaimToken: uuidPointer(uuid.New())}
	if err := worker.processOne(context.Background(), op); !errors.Is(err, storeErr) {
		t.Fatalf("completion error = %v, want store error", err)
	}

	store = &walletStoreFake{}
	client := &walletClientFake{reserveErr: &out.OperationClientError{Code: "Canceled", Cause: context.Canceled}}
	worker = NewWalletOperationWorker(store, client, time.Second, 2*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := worker.processOne(ctx, op); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled processOne() error = %v, want context.Canceled", err)
	}
	if store.action != "" {
		t.Fatalf("store action after cancellation = %q, want no state update", store.action)
	}
}

func TestPortfolioWorkerPropagatesClaimTokenFailure(t *testing.T) {
	store := &portfolioStoreFake{err: domain.ErrPortfolioOperationClaimLost}
	worker := NewPortfolioOperationWorker(store, &portfolioClientFake{}, time.Second, 2*time.Second)
	op := &domain.PortfolioOperation{ID: uuid.New(), OrderID: uuid.New(), UserID: uuid.New(), Type: domain.PortfolioOperationReserve, ClaimToken: uuidPointer(uuid.New())}
	if err := worker.processOne(context.Background(), op); !errors.Is(err, domain.ErrPortfolioOperationClaimLost) {
		t.Fatalf("completion error = %v, want Portfolio claim-lost error", err)
	}
}

func TestPortfolioWorkerReservationReleaseRetryAndPermanentFailure(t *testing.T) {
	store, client := &portfolioStoreFake{}, &portfolioClientFake{}
	worker := NewPortfolioOperationWorker(store, client, time.Second, 2*time.Second)
	op := &domain.PortfolioOperation{ID: uuid.New(), OrderID: uuid.New(), UserID: uuid.New(), Type: domain.PortfolioOperationReserve,
		Symbol: "INFY", Quantity: 7, IdempotencyKey: "reserve-key", ClaimToken: uuidPointer(uuid.New())}
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatalf("reservation processOne() error = %v", err)
	}
	if !client.reserveCalled || client.reserve.OrderID != op.OrderID || client.reserve.UserID != op.UserID || client.reserve.Symbol != op.Symbol || client.reserve.Quantity != op.Quantity || client.reserve.IdempotencyKey != op.IdempotencyKey || store.action != "reserve-complete" {
		t.Fatalf("Portfolio reservation request/action = %+v/%q", client.reserve, store.action)
	}

	op.Type = domain.PortfolioOperationRelease
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatalf("release processOne() error = %v", err)
	}
	if !client.releaseCalled || client.release.OrderID != op.OrderID || client.release.IdempotencyKey != op.IdempotencyKey || store.action != "release-complete" {
		t.Fatalf("Portfolio release request/action = %+v/%q", client.release, store.action)
	}

	store, client = &portfolioStoreFake{}, &portfolioClientFake{reserveErr: &out.OperationClientError{Code: "Unavailable", Retryable: true}}
	worker = NewPortfolioOperationWorker(store, client, time.Second, 2*time.Second)
	op.Type, op.Attempts = domain.PortfolioOperationReserve, 2
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatalf("transient processOne() error = %v", err)
	}
	if store.action != "retry" || store.delay != 2*time.Second {
		t.Fatalf("retry action/delay = %q/%s", store.action, store.delay)
	}

	store, client = &portfolioStoreFake{}, &portfolioClientFake{reserveErr: &out.OperationClientError{Code: "FailedPrecondition"}}
	worker = NewPortfolioOperationWorker(store, client, time.Second, 2*time.Second)
	if err := worker.processOne(context.Background(), op); err != nil {
		t.Fatalf("permanent processOne() error = %v", err)
	}
	if store.action != "reserve-failed" || store.code != "FailedPrecondition:INSUFFICIENT_SHARES" {
		t.Fatalf("permanent action/code = %q/%q", store.action, store.code)
	}
}

func uuidPointer(id uuid.UUID) *uuid.UUID { return &id }

package postgres

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
)

type walletOperationStoreStub struct {
	claimed *model.WalletOperation
	seen    *model.WalletOperation
	err     error
}

func (s *walletOperationStoreStub) ClaimNext(context.Context, time.Duration) (*model.WalletOperation, error) {
	return s.claimed, s.err
}
func (s *walletOperationStoreStub) Retry(_ context.Context, op *model.WalletOperation, _ string, _ time.Duration) error {
	s.seen = op
	return s.err
}
func (s *walletOperationStoreStub) CompleteReservation(_ context.Context, op *model.WalletOperation) error {
	s.seen = op
	return s.err
}
func (s *walletOperationStoreStub) FailReservation(_ context.Context, op *model.WalletOperation, _, _ string) error {
	s.seen = op
	return s.err
}
func (s *walletOperationStoreStub) CompleteRelease(_ context.Context, op *model.WalletOperation) error {
	s.seen = op
	return s.err
}
func (s *walletOperationStoreStub) FailPermanently(_ context.Context, op *model.WalletOperation, _ string) error {
	s.seen = op
	return s.err
}

type portfolioOperationStoreStub struct {
	claimed *model.PortfolioOperation
	seen    *model.PortfolioOperation
	err     error
}

func (s *portfolioOperationStoreStub) ClaimNext(context.Context, time.Duration) (*model.PortfolioOperation, error) {
	return s.claimed, s.err
}
func (s *portfolioOperationStoreStub) Retry(_ context.Context, op *model.PortfolioOperation, _ string, _ time.Duration) error {
	s.seen = op
	return s.err
}
func (s *portfolioOperationStoreStub) CompleteReservation(_ context.Context, op *model.PortfolioOperation) error {
	s.seen = op
	return s.err
}
func (s *portfolioOperationStoreStub) FailReservation(_ context.Context, op *model.PortfolioOperation, _, _ string) error {
	s.seen = op
	return s.err
}
func (s *portfolioOperationStoreStub) CompleteRelease(_ context.Context, op *model.PortfolioOperation) error {
	s.seen = op
	return s.err
}
func (s *portfolioOperationStoreStub) FailPermanently(_ context.Context, op *model.PortfolioOperation, _ string) error {
	s.seen = op
	return s.err
}

func TestWalletOperationStoreAdapterMapsClaimAndPreservesLeaseFields(t *testing.T) {
	lockedUntil := time.Date(2026, 8, 9, 10, 11, 12, 0, time.UTC)
	claimToken, userID, orderID := uuid.New(), uuid.New(), uuid.New()
	lastError := "UNAVAILABLE"
	record := &model.WalletOperation{
		ID: uuid.New(), OrderID: orderID, UserID: userID, Type: model.WalletOperationReserve,
		Status: model.WalletOperationProcessing, AmountPaise: 12345, IdempotencyKey: "wallet-op-key",
		Attempts: 4, AvailableAt: lockedUntil.Add(-time.Minute), LockedUntil: &lockedUntil,
		ClaimToken: &claimToken, LastErrorCode: &lastError, CreatedAt: lockedUntil.Add(-time.Hour), UpdatedAt: lockedUntil,
	}
	store := &walletOperationStoreStub{claimed: record}
	adapter := newWalletOperationStoreAdapter(store)

	got, err := adapter.ClaimNext(context.Background(), time.Second)
	if err != nil {
		t.Fatalf("ClaimNext() error = %v", err)
	}
	want := fromWalletOperationRecord(*record)
	if !reflect.DeepEqual(got, &want) {
		t.Fatalf("ClaimNext() = %#v, want %#v", got, &want)
	}
	if got.ClaimToken == nil || *got.ClaimToken != claimToken || got.LockedUntil == nil || !got.LockedUntil.Equal(lockedUntil) {
		t.Fatalf("claim token or lease timestamp was not preserved: %#v", got)
	}

	if err := adapter.Retry(context.Background(), got, "UNAVAILABLE", 2*time.Second); err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if !reflect.DeepEqual(store.seen, record) {
		t.Fatalf("mapped retry record = %#v, want %#v", store.seen, record)
	}
}

func TestPortfolioOperationStoreAdapterMapsClaimAndPreservesLeaseFields(t *testing.T) {
	lockedUntil := time.Date(2026, 9, 10, 11, 12, 13, 0, time.UTC)
	claimToken, userID, orderID := uuid.New(), uuid.New(), uuid.New()
	lastError := "DEADLINE_EXCEEDED"
	record := &model.PortfolioOperation{
		ID: uuid.New(), OrderID: orderID, UserID: userID, Type: model.PortfolioOperationRelease,
		Status: model.PortfolioOperationProcessing, Symbol: "RELIANCE", Quantity: 12, IdempotencyKey: "portfolio-op-key",
		Attempts: 3, AvailableAt: lockedUntil.Add(-time.Minute), LockedUntil: &lockedUntil,
		ClaimToken: &claimToken, LastErrorCode: &lastError, CreatedAt: lockedUntil.Add(-time.Hour), UpdatedAt: lockedUntil,
	}
	store := &portfolioOperationStoreStub{claimed: record}
	adapter := newPortfolioOperationStoreAdapter(store)

	got, err := adapter.ClaimNext(context.Background(), time.Second)
	if err != nil {
		t.Fatalf("ClaimNext() error = %v", err)
	}
	want := fromPortfolioOperationRecord(*record)
	if !reflect.DeepEqual(got, &want) {
		t.Fatalf("ClaimNext() = %#v, want %#v", got, &want)
	}
	if got.ClaimToken == nil || *got.ClaimToken != claimToken || got.LockedUntil == nil || !got.LockedUntil.Equal(lockedUntil) {
		t.Fatalf("claim token or lease timestamp was not preserved: %#v", got)
	}

	if err := adapter.CompleteRelease(context.Background(), got); err != nil {
		t.Fatalf("CompleteRelease() error = %v", err)
	}
	if !reflect.DeepEqual(store.seen, record) {
		t.Fatalf("mapped completion record = %#v, want %#v", store.seen, record)
	}
}

func TestOperationStoreAdaptersPreserveNilHandling(t *testing.T) {
	walletStore := &walletOperationStoreStub{}
	wallet := newWalletOperationStoreAdapter(walletStore)
	if got, err := wallet.ClaimNext(context.Background(), time.Second); err != nil || got != nil {
		t.Fatalf("Wallet ClaimNext() = (%v, %v), want (nil, nil)", got, err)
	}
	if err := wallet.CompleteReservation(context.Background(), nil); err != nil || walletStore.seen != nil {
		t.Fatalf("Wallet nil completion = (seen %v, err %v), want (nil, nil)", walletStore.seen, err)
	}

	portfolioStore := &portfolioOperationStoreStub{}
	portfolio := newPortfolioOperationStoreAdapter(portfolioStore)
	if got, err := portfolio.ClaimNext(context.Background(), time.Second); err != nil || got != nil {
		t.Fatalf("Portfolio ClaimNext() = (%v, %v), want (nil, nil)", got, err)
	}
	if err := portfolio.CompleteReservation(context.Background(), nil); err != nil || portfolioStore.seen != nil {
		t.Fatalf("Portfolio nil completion = (seen %v, err %v), want (nil, nil)", portfolioStore.seen, err)
	}
}

func TestOperationStoreAdaptersPreserveErrorIdentity(t *testing.T) {
	walletErr := fmt.Errorf("wallet completion: %w", domain.ErrWalletOperationClaimLost)
	wallet := newWalletOperationStoreAdapter(&walletOperationStoreStub{err: walletErr})
	if err := wallet.Retry(context.Background(), &domain.WalletOperation{}, "UNAVAILABLE", time.Second); !errors.Is(err, domain.ErrWalletOperationClaimLost) {
		t.Fatalf("Wallet Retry() error = %v, want errors.Is claim-lost", err)
	}

	portfolioErr := fmt.Errorf("portfolio completion: %w", domain.ErrPortfolioOperationClaimLost)
	portfolio := newPortfolioOperationStoreAdapter(&portfolioOperationStoreStub{err: portfolioErr})
	if err := portfolio.Retry(context.Background(), &domain.PortfolioOperation{}, "UNAVAILABLE", time.Second); !errors.Is(err, domain.ErrPortfolioOperationClaimLost) {
		t.Fatalf("Portfolio Retry() error = %v, want errors.Is claim-lost", err)
	}
}

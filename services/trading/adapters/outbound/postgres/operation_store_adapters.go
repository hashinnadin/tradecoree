package postgres

import (
	"context"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
)

type walletOperationStoreRepository interface {
	ClaimNext(context.Context, time.Duration) (*model.WalletOperation, error)
	Retry(context.Context, *model.WalletOperation, string, time.Duration) error
	CompleteReservation(context.Context, *model.WalletOperation) error
	FailReservation(context.Context, *model.WalletOperation, string, string) error
	CompleteRelease(context.Context, *model.WalletOperation) error
	FailPermanently(context.Context, *model.WalletOperation, string) error
}

// WalletOperationStoreAdapter translates the application-owned Wallet
// operation port to the existing GORM repository without changing its
// transaction-owning methods.
type WalletOperationStoreAdapter struct {
	repo walletOperationStoreRepository
}

func NewWalletOperationStoreAdapter(repo *WalletOperationRepository) *WalletOperationStoreAdapter {
	return &WalletOperationStoreAdapter{repo: repo}
}

func newWalletOperationStoreAdapter(repo walletOperationStoreRepository) *WalletOperationStoreAdapter {
	return &WalletOperationStoreAdapter{repo: repo}
}

var _ out.WalletOperationStore = (*WalletOperationStoreAdapter)(nil)

func (a *WalletOperationStoreAdapter) ClaimNext(ctx context.Context, lease time.Duration) (*domain.WalletOperation, error) {
	operation, err := a.repo.ClaimNext(ctx, lease)
	if err != nil || operation == nil {
		return nil, err
	}
	result := fromWalletOperationRecord(*operation)
	return &result, nil
}

func (a *WalletOperationStoreAdapter) Retry(ctx context.Context, operation *domain.WalletOperation, code string, delay time.Duration) error {
	return a.repo.Retry(ctx, walletOperationRecordPointer(operation), code, delay)
}

func (a *WalletOperationStoreAdapter) CompleteReservation(ctx context.Context, operation *domain.WalletOperation) error {
	return a.repo.CompleteReservation(ctx, walletOperationRecordPointer(operation))
}

func (a *WalletOperationStoreAdapter) FailReservation(ctx context.Context, operation *domain.WalletOperation, code, rejectCode string) error {
	return a.repo.FailReservation(ctx, walletOperationRecordPointer(operation), code, rejectCode)
}

func (a *WalletOperationStoreAdapter) CompleteRelease(ctx context.Context, operation *domain.WalletOperation) error {
	return a.repo.CompleteRelease(ctx, walletOperationRecordPointer(operation))
}

func (a *WalletOperationStoreAdapter) FailPermanently(ctx context.Context, operation *domain.WalletOperation, code string) error {
	return a.repo.FailPermanently(ctx, walletOperationRecordPointer(operation), code)
}

func walletOperationRecordPointer(operation *domain.WalletOperation) *model.WalletOperation {
	if operation == nil {
		return nil
	}
	record := toWalletOperationRecord(operation)
	return &record
}

type portfolioOperationStoreRepository interface {
	ClaimNext(context.Context, time.Duration) (*model.PortfolioOperation, error)
	Retry(context.Context, *model.PortfolioOperation, string, time.Duration) error
	CompleteReservation(context.Context, *model.PortfolioOperation) error
	FailReservation(context.Context, *model.PortfolioOperation, string, string) error
	CompleteRelease(context.Context, *model.PortfolioOperation) error
	FailPermanently(context.Context, *model.PortfolioOperation, string) error
}

// PortfolioOperationStoreAdapter translates the application-owned Portfolio
// operation port to the existing GORM repository without changing its
// transaction-owning methods.
type PortfolioOperationStoreAdapter struct {
	repo portfolioOperationStoreRepository
}

func NewPortfolioOperationStoreAdapter(repo *PortfolioOperationRepository) *PortfolioOperationStoreAdapter {
	return &PortfolioOperationStoreAdapter{repo: repo}
}

func newPortfolioOperationStoreAdapter(repo portfolioOperationStoreRepository) *PortfolioOperationStoreAdapter {
	return &PortfolioOperationStoreAdapter{repo: repo}
}

var _ out.PortfolioOperationStore = (*PortfolioOperationStoreAdapter)(nil)

func (a *PortfolioOperationStoreAdapter) ClaimNext(ctx context.Context, lease time.Duration) (*domain.PortfolioOperation, error) {
	operation, err := a.repo.ClaimNext(ctx, lease)
	if err != nil || operation == nil {
		return nil, err
	}
	result := fromPortfolioOperationRecord(*operation)
	return &result, nil
}

func (a *PortfolioOperationStoreAdapter) Retry(ctx context.Context, operation *domain.PortfolioOperation, code string, delay time.Duration) error {
	return a.repo.Retry(ctx, portfolioOperationRecordPointer(operation), code, delay)
}

func (a *PortfolioOperationStoreAdapter) CompleteReservation(ctx context.Context, operation *domain.PortfolioOperation) error {
	return a.repo.CompleteReservation(ctx, portfolioOperationRecordPointer(operation))
}

func (a *PortfolioOperationStoreAdapter) FailReservation(ctx context.Context, operation *domain.PortfolioOperation, code, rejectCode string) error {
	return a.repo.FailReservation(ctx, portfolioOperationRecordPointer(operation), code, rejectCode)
}

func (a *PortfolioOperationStoreAdapter) CompleteRelease(ctx context.Context, operation *domain.PortfolioOperation) error {
	return a.repo.CompleteRelease(ctx, portfolioOperationRecordPointer(operation))
}

func (a *PortfolioOperationStoreAdapter) FailPermanently(ctx context.Context, operation *domain.PortfolioOperation, code string) error {
	return a.repo.FailPermanently(ctx, portfolioOperationRecordPointer(operation), code)
}

func portfolioOperationRecordPointer(operation *domain.PortfolioOperation) *model.PortfolioOperation {
	if operation == nil {
		return nil
	}
	record := toPortfolioOperationRecord(operation)
	return &record
}

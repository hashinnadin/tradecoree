package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/application/port/out"
	"github.com/hashinnadin/TradeCore/services/wallet/domain"
)

type walletRepositoryFake struct {
	wallet      domain.Wallet
	transaction uuid.UUID
	history     []domain.WalletTransaction
	err         error
	calls       int
	lastFunds   out.FundsOperation
	lastQuery   out.TransactionHistoryQuery
}

func (f *walletRepositoryFake) CreateWallet(_ context.Context, userID uuid.UUID) (domain.Wallet, error) {
	f.calls++
	if f.err != nil {
		return domain.Wallet{}, f.err
	}
	wallet := f.wallet
	wallet.UserID = userID
	return wallet, nil
}
func (f *walletRepositoryFake) AddFunds(_ context.Context, operation out.FundsOperation) (out.WalletOperationResult, error) {
	f.calls++
	f.lastFunds = operation
	return out.WalletOperationResult{Wallet: f.wallet, TransactionID: f.transaction}, f.err
}
func (f *walletRepositoryFake) WithdrawFunds(_ context.Context, operation out.FundsOperation) (out.WalletOperationResult, error) {
	f.calls++
	f.lastFunds = operation
	return out.WalletOperationResult{Wallet: f.wallet, TransactionID: f.transaction}, f.err
}
func (f *walletRepositoryFake) GetBalance(context.Context, uuid.UUID) (domain.Wallet, error) {
	f.calls++
	return f.wallet, f.err
}
func (f *walletRepositoryFake) GetTransactionHistory(_ context.Context, query out.TransactionHistoryQuery) ([]domain.WalletTransaction, error) {
	f.calls++
	f.lastQuery = query
	return f.history, f.err
}
func (f *walletRepositoryFake) ReserveFunds(_ context.Context, operation out.FundsOperation) (domain.Wallet, error) {
	f.calls++
	f.lastFunds = operation
	return f.wallet, f.err
}
func (f *walletRepositoryFake) ReleaseFunds(_ context.Context, operation out.FundsOperation) (domain.Wallet, error) {
	f.calls++
	f.lastFunds = operation
	return f.wallet, f.err
}
func (f *walletRepositoryFake) SettleFunds(_ context.Context, operation out.FundsOperation) (out.WalletOperationResult, error) {
	f.calls++
	f.lastFunds = operation
	return out.WalletOperationResult{Wallet: f.wallet, TransactionID: f.transaction}, f.err
}

func TestWalletUseCaseDelegatesOperations(t *testing.T) {
	userID, orderID, transactionID := uuid.New(), uuid.New(), uuid.New()
	wallet := domain.Wallet{ID: uuid.New(), UserID: userID, Currency: "INR", AvailableBalance: 80000, ReservedBalance: 20000}
	createdAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	repository := &walletRepositoryFake{
		wallet: wallet, transaction: transactionID,
		history: []domain.WalletTransaction{{ID: transactionID, Type: domain.TransactionDeposit, Amount: 500, Status: domain.TransactionCompleted, CreatedAt: createdAt}},
	}
	useCase := NewWalletUseCase(repository)
	ctx := context.Background()

	deposit, err := useCase.AddFunds(ctx, AddFundsRequest{UserID: userID, AmountPaise: 500, IdempotencyKey: "deposit-1"})
	if err != nil || deposit.TransactionID != transactionID || deposit.Wallet.AvailableBalance != wallet.AvailableBalance {
		t.Fatalf("AddFunds result = %#v, error = %v", deposit, err)
	}
	withdrawal, err := useCase.WithdrawFunds(ctx, WithdrawFundsRequest{UserID: userID, AmountPaise: 250, IdempotencyKey: "withdraw-1"})
	if err != nil || withdrawal.TransactionID != transactionID {
		t.Fatalf("WithdrawFunds result = %#v, error = %v", withdrawal, err)
	}
	balance, err := useCase.GetBalance(ctx, GetBalanceRequest{UserID: userID})
	if err != nil || balance.ID != wallet.ID {
		t.Fatalf("GetBalance result = %#v, error = %v", balance, err)
	}
	history, err := useCase.GetTransactionHistory(ctx, GetTransactionHistoryRequest{UserID: userID, Limit: 7, Offset: 3})
	if err != nil || len(history) != 1 || !history[0].CreatedAt.Equal(createdAt) {
		t.Fatalf("GetTransactionHistory result = %#v, error = %v", history, err)
	}
	if repository.lastQuery.Limit != 7 || repository.lastQuery.Offset != 3 {
		t.Fatalf("history query = %#v", repository.lastQuery)
	}
	reserved, err := useCase.ReserveFunds(ctx, ReserveFundsRequest{UserID: userID, OrderID: orderID, AmountPaise: 1000, IdempotencyKey: "reserve-1"})
	if err != nil || reserved.ReservedBalance != wallet.ReservedBalance {
		t.Fatalf("ReserveFunds result = %#v, error = %v", reserved, err)
	}
	released, err := useCase.ReleaseFunds(ctx, ReleaseFundsRequest{UserID: userID, OrderID: orderID, AmountPaise: 300, IdempotencyKey: "release-1"})
	if err != nil || released.ID != wallet.ID {
		t.Fatalf("ReleaseFunds result = %#v, error = %v", released, err)
	}
	settled, err := useCase.SettleFunds(ctx, SettleFundsRequest{UserID: userID, OrderID: orderID, AmountPaise: 700, IdempotencyKey: "settle-1"})
	if err != nil || settled.TransactionID != transactionID {
		t.Fatalf("SettleFunds result = %#v, error = %v", settled, err)
	}
	created, err := useCase.CreateWallet(ctx, userID)
	if err != nil || created.UserID != userID {
		t.Fatalf("CreateWallet result = %#v, error = %v", created, err)
	}
	if repository.calls != 8 {
		t.Fatalf("repository calls = %d, want 8", repository.calls)
	}
}

func TestWalletUseCaseRejectsInvalidRequestsBeforeRepository(t *testing.T) {
	repository := &walletRepositoryFake{}
	useCase := NewWalletUseCase(repository)
	userID, orderID := uuid.New(), uuid.New()
	tests := []struct {
		name string
		call func() error
		want error
	}{
		{"deposit missing user", func() error {
			_, err := useCase.AddFunds(context.Background(), AddFundsRequest{AmountPaise: 1, IdempotencyKey: "k"})
			return err
		}, ErrUserIDRequired},
		{"deposit nonpositive amount", func() error {
			_, err := useCase.AddFunds(context.Background(), AddFundsRequest{UserID: userID, IdempotencyKey: "k"})
			return err
		}, ErrInvalidAmount},
		{"deposit negative amount", func() error {
			_, err := useCase.AddFunds(context.Background(), AddFundsRequest{UserID: userID, AmountPaise: -1, IdempotencyKey: "k"})
			return err
		}, ErrInvalidAmount},
		{"balance missing user", func() error {
			_, err := useCase.GetBalance(context.Background(), GetBalanceRequest{})
			return err
		}, ErrUserIDRequired},
		{"deposit missing key", func() error {
			_, err := useCase.AddFunds(context.Background(), AddFundsRequest{UserID: userID, AmountPaise: 1})
			return err
		}, ErrIdempotencyKeyRequired},
		{"reserve missing order", func() error {
			_, err := useCase.ReserveFunds(context.Background(), ReserveFundsRequest{UserID: userID, AmountPaise: 1, IdempotencyKey: "k"})
			return err
		}, ErrInvalidWalletOrOrderID},
		{"release nonpositive amount", func() error {
			_, err := useCase.ReleaseFunds(context.Background(), ReleaseFundsRequest{UserID: userID, OrderID: orderID, IdempotencyKey: "k"})
			return err
		}, ErrInvalidReleaseAmount},
		{"settle missing key", func() error {
			_, err := useCase.SettleFunds(context.Background(), SettleFundsRequest{UserID: userID, OrderID: orderID, AmountPaise: 1})
			return err
		}, ErrIdempotencyKeyRequired},
		{"history missing user", func() error {
			_, err := useCase.GetTransactionHistory(context.Background(), GetTransactionHistoryRequest{})
			return err
		}, ErrUserIDRequired},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.call(); !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
	if repository.calls != 0 {
		t.Fatal("invalid requests must be rejected before calling the repository")
	}
}

func TestWalletUseCaseReturnsRepositoryErrors(t *testing.T) {
	want := errors.New("repository unavailable")
	repository := &walletRepositoryFake{err: want}
	useCase := NewWalletUseCase(repository)
	_, err := useCase.AddFunds(context.Background(), AddFundsRequest{UserID: uuid.New(), AmountPaise: 1, IdempotencyKey: "deposit-1"})
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want repository error %v", err, want)
	}
}

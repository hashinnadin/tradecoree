package out

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// WalletSnapshot is the application-facing view of a wallet. Amounts are paise.
type WalletSnapshot struct {
	ID               uuid.UUID
	UserID           uuid.UUID
	Currency         string
	AvailableBalance int64
	ReservedBalance  int64
}

// TransactionRecord is the application-facing view of an immutable ledger entry.
type TransactionRecord struct {
	ID             uuid.UUID
	Type           string
	AmountPaise    int64
	Status         string
	IdempotencyKey string
	OrderID        *uuid.UUID
	CreatedAt      time.Time
}

// FundsOperation describes one complete atomic Wallet operation.
// Implementations must persist its balance effect and ledger row together.
type FundsOperation struct {
	UserID         uuid.UUID
	OrderID        uuid.UUID
	AmountPaise    int64
	IdempotencyKey string
}

type WalletOperationResult struct {
	Wallet        WalletSnapshot
	TransactionID uuid.UUID
}

type TransactionHistoryQuery struct {
	UserID uuid.UUID
	Limit  int
	Offset int
}

// WalletRepository is the application-owned persistence port. Each financial
// write represents a complete atomic operation, not separate balance and ledger
// mutations.
type WalletRepository interface {
	CreateWallet(context.Context, uuid.UUID) (WalletSnapshot, error)
	AddFunds(context.Context, FundsOperation) (WalletOperationResult, error)
	WithdrawFunds(context.Context, FundsOperation) (WalletOperationResult, error)
	GetBalance(context.Context, uuid.UUID) (WalletSnapshot, error)
	GetTransactionHistory(context.Context, TransactionHistoryQuery) ([]TransactionRecord, error)
	ReserveFunds(context.Context, FundsOperation) (WalletSnapshot, error)
	ReleaseFunds(context.Context, FundsOperation) (WalletSnapshot, error)
	SettleFunds(context.Context, FundsOperation) (WalletOperationResult, error)
}

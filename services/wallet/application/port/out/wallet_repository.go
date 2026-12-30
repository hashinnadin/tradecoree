package out

import (
	"context"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/domain"
)

// FundsOperation describes one complete atomic Wallet operation.
// Implementations must persist its balance effect and ledger row together.
type FundsOperation struct {
	UserID         uuid.UUID
	OrderID        uuid.UUID
	AmountPaise    int64
	IdempotencyKey string
}

type WalletOperationResult struct {
	Wallet        domain.Wallet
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
	CreateWallet(context.Context, uuid.UUID) (domain.Wallet, error)
	AddFunds(context.Context, FundsOperation) (WalletOperationResult, error)
	WithdrawFunds(context.Context, FundsOperation) (WalletOperationResult, error)
	GetBalance(context.Context, uuid.UUID) (domain.Wallet, error)
	GetTransactionHistory(context.Context, TransactionHistoryQuery) ([]domain.WalletTransaction, error)
	ReserveFunds(context.Context, FundsOperation) (domain.Wallet, error)
	ReleaseFunds(context.Context, FundsOperation) (domain.Wallet, error)
	SettleFunds(context.Context, FundsOperation) (WalletOperationResult, error)
}

package adapter

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/application/port/out"
	"github.com/hashinnadin/TradeCore/services/wallet/application/usecase"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/model"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/service"
	"gorm.io/gorm"
)

// WalletServiceAdapter temporarily exposes the existing GORM-backed service
// through the application-owned port while persistence is migrated in Step 3.
type WalletServiceAdapter struct {
	service *service.WalletService
}

var _ out.WalletRepository = (*WalletServiceAdapter)(nil)

func NewWalletServiceAdapter(walletService *service.WalletService) *WalletServiceAdapter {
	return &WalletServiceAdapter{service: walletService}
}

func (a *WalletServiceAdapter) CreateWallet(ctx context.Context, userID uuid.UUID) (out.WalletSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return out.WalletSnapshot{}, err
	}
	wallet, err := a.service.CreateWallet(userID)
	if err != nil {
		return out.WalletSnapshot{}, mapLegacyError(err)
	}
	return walletSnapshot(wallet), nil
}

func (a *WalletServiceAdapter) AddFunds(ctx context.Context, operation out.FundsOperation) (out.WalletOperationResult, error) {
	if err := ctx.Err(); err != nil {
		return out.WalletOperationResult{}, err
	}
	wallet, transactionID, err := a.service.AddFunds(operation.UserID, operation.AmountPaise, operation.IdempotencyKey)
	if err != nil {
		return out.WalletOperationResult{}, mapLegacyError(err)
	}
	return out.WalletOperationResult{Wallet: walletSnapshot(wallet), TransactionID: transactionID}, nil
}

func (a *WalletServiceAdapter) WithdrawFunds(ctx context.Context, operation out.FundsOperation) (out.WalletOperationResult, error) {
	if err := ctx.Err(); err != nil {
		return out.WalletOperationResult{}, err
	}
	wallet, transactionID, err := a.service.WithdrawFunds(operation.UserID, operation.AmountPaise, operation.IdempotencyKey)
	if err != nil {
		return out.WalletOperationResult{}, mapLegacyError(err)
	}
	return out.WalletOperationResult{Wallet: walletSnapshot(wallet), TransactionID: transactionID}, nil
}

func (a *WalletServiceAdapter) GetBalance(ctx context.Context, userID uuid.UUID) (out.WalletSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return out.WalletSnapshot{}, err
	}
	wallet, err := a.service.GetBalance(userID)
	if err != nil {
		return out.WalletSnapshot{}, mapLegacyError(err)
	}
	return walletSnapshot(wallet), nil
}

func (a *WalletServiceAdapter) GetTransactionHistory(ctx context.Context, query out.TransactionHistoryQuery) ([]out.TransactionRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	transactions, err := a.service.GetTransactionHistory(query.UserID, query.Limit, query.Offset)
	if err != nil {
		return nil, mapLegacyError(err)
	}
	result := make([]out.TransactionRecord, 0, len(transactions))
	for _, transaction := range transactions {
		result = append(result, out.TransactionRecord{
			ID: transaction.ID, Type: string(transaction.Type), AmountPaise: transaction.Amount,
			Status: string(transaction.Status), IdempotencyKey: transaction.IdempotencyKey,
			OrderID: transaction.OrderID, CreatedAt: transaction.CreatedAt,
		})
	}
	return result, nil
}

func (a *WalletServiceAdapter) ReserveFunds(ctx context.Context, operation out.FundsOperation) (out.WalletSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return out.WalletSnapshot{}, err
	}
	wallet, err := a.service.ReserveFunds(operation.UserID, operation.OrderID, operation.AmountPaise, operation.IdempotencyKey)
	if err != nil {
		return out.WalletSnapshot{}, mapLegacyError(err)
	}
	return walletSnapshot(wallet), nil
}

func (a *WalletServiceAdapter) ReleaseFunds(ctx context.Context, operation out.FundsOperation) (out.WalletSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return out.WalletSnapshot{}, err
	}
	wallet, err := a.service.ReleaseFunds(operation.UserID, operation.OrderID, operation.AmountPaise, operation.IdempotencyKey)
	if err != nil {
		return out.WalletSnapshot{}, mapLegacyError(err)
	}
	return walletSnapshot(wallet), nil
}

func (a *WalletServiceAdapter) SettleFunds(ctx context.Context, operation out.FundsOperation) (out.WalletOperationResult, error) {
	if err := ctx.Err(); err != nil {
		return out.WalletOperationResult{}, err
	}
	wallet, transactionID, err := a.service.SettleFunds(operation.UserID, operation.OrderID, operation.AmountPaise, operation.IdempotencyKey)
	if err != nil {
		return out.WalletOperationResult{}, mapLegacyError(err)
	}
	return out.WalletOperationResult{Wallet: walletSnapshot(wallet), TransactionID: transactionID}, nil
}

func walletSnapshot(wallet *model.Wallet) out.WalletSnapshot {
	return out.WalletSnapshot{
		ID: wallet.ID, UserID: wallet.UserID, Currency: wallet.Currency,
		AvailableBalance: wallet.AvailableBalance, ReservedBalance: wallet.ReservedBalance,
	}
}

func mapLegacyError(err error) error {
	switch {
	case errors.Is(err, model.ErrUserIDRequired):
		return usecase.ErrUserIDRequired
	case errors.Is(err, model.ErrInvalidWalletOrOrderID):
		return usecase.ErrInvalidWalletOrOrderID
	case errors.Is(err, model.ErrInvalidAmount):
		return usecase.ErrInvalidAmount
	case errors.Is(err, model.ErrInvalidReleaseAmount):
		return usecase.ErrInvalidReleaseAmount
	case errors.Is(err, model.ErrIdempotencyKeyRequired):
		return usecase.ErrIdempotencyKeyRequired
	case errors.Is(err, model.ErrWalletNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		return usecase.ErrWalletNotFound
	case errors.Is(err, model.ErrInsufficientBalance):
		return usecase.ErrInsufficientBalance
	case errors.Is(err, model.ErrInsufficientReservedFunds):
		return usecase.ErrInsufficientReservedFunds
	case errors.Is(err, model.ErrIdempotencyKeyConflict):
		return usecase.ErrIdempotencyKeyConflict
	case errors.Is(err, model.ErrDuplicateOrderReservation):
		return usecase.ErrDuplicateOrderReservation
	case errors.Is(err, model.ErrDuplicateSettlement):
		return usecase.ErrDuplicateSettlement
	case errors.Is(err, model.ErrReleaseExceedsReservation):
		return usecase.ErrReleaseExceedsReservation
	case errors.Is(err, model.ErrReleasedExceedsReservation):
		return usecase.ErrReleasedExceedsReservation
	case errors.Is(err, model.ErrBalanceOverflow):
		return usecase.ErrBalanceOverflow
	case errors.Is(err, model.ErrReservedBalanceOverflow):
		return usecase.ErrReservedBalanceOverflow
	default:
		return err
	}
}

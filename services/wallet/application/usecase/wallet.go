package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/application/port/out"
	"github.com/hashinnadin/TradeCore/services/wallet/domain"
)

var (
	ErrUserIDRequired             = domain.ErrUserIDRequired
	ErrInvalidWalletOrOrderID     = domain.ErrInvalidWalletOrOrderID
	ErrInvalidAmount              = domain.ErrInvalidAmount
	ErrInvalidReleaseAmount       = domain.ErrInvalidReleaseAmount
	ErrIdempotencyKeyRequired     = domain.ErrIdempotencyKeyRequired
	ErrWalletNotFound             = domain.ErrWalletNotFound
	ErrInsufficientBalance        = domain.ErrInsufficientBalance
	ErrInsufficientReservedFunds  = domain.ErrInsufficientReservedFunds
	ErrIdempotencyKeyConflict     = domain.ErrIdempotencyKeyConflict
	ErrDuplicateOrderReservation  = domain.ErrDuplicateOrderReservation
	ErrDuplicateSettlement        = domain.ErrDuplicateSettlement
	ErrReleaseExceedsReservation  = domain.ErrReleaseExceedsReservation
	ErrReleasedExceedsReservation = domain.ErrReleasedExceedsReservation
	ErrBalanceOverflow            = domain.ErrBalanceOverflow
	ErrReservedBalanceOverflow    = domain.ErrReservedBalanceOverflow
)

type WalletUseCase struct {
	repository out.WalletRepository
}

func NewWalletUseCase(repository out.WalletRepository) *WalletUseCase {
	return &WalletUseCase{repository: repository}
}

type WalletResult struct {
	ID               uuid.UUID
	UserID           uuid.UUID
	Currency         string
	AvailableBalance int64
	ReservedBalance  int64
}

type TransactionResult struct {
	ID             uuid.UUID
	Type           string
	AmountPaise    int64
	Status         string
	IdempotencyKey string
	OrderID        *uuid.UUID
	CreatedAt      time.Time
}

type AddFundsRequest struct {
	UserID         uuid.UUID
	AmountPaise    int64
	IdempotencyKey string
}

type WithdrawFundsRequest = AddFundsRequest

type GetBalanceRequest struct{ UserID uuid.UUID }

type GetTransactionHistoryRequest struct {
	UserID uuid.UUID
	Limit  int
	Offset int
}

type ReserveFundsRequest struct {
	UserID         uuid.UUID
	OrderID        uuid.UUID
	AmountPaise    int64
	IdempotencyKey string
}

type ReleaseFundsRequest = ReserveFundsRequest
type SettleFundsRequest = ReserveFundsRequest

type WalletOperationResult struct {
	Wallet        WalletResult
	TransactionID uuid.UUID
}

func (u *WalletUseCase) CreateWallet(ctx context.Context, userID uuid.UUID) (*WalletResult, error) {
	if userID == uuid.Nil {
		return nil, ErrUserIDRequired
	}
	wallet, err := u.repository.CreateWallet(ctx, userID)
	if err != nil {
		return nil, err
	}
	return walletResult(wallet), nil
}

func (u *WalletUseCase) AddFunds(ctx context.Context, request AddFundsRequest) (*WalletOperationResult, error) {
	if err := validateFundsRequest(request.UserID, request.AmountPaise, request.IdempotencyKey); err != nil {
		return nil, err
	}
	result, err := u.repository.AddFunds(ctx, out.FundsOperation{
		UserID: request.UserID, AmountPaise: request.AmountPaise, IdempotencyKey: request.IdempotencyKey,
	})
	if err != nil {
		return nil, err
	}
	return &WalletOperationResult{Wallet: *walletResult(result.Wallet), TransactionID: result.TransactionID}, nil
}

func (u *WalletUseCase) WithdrawFunds(ctx context.Context, request WithdrawFundsRequest) (*WalletOperationResult, error) {
	if err := validateFundsRequest(request.UserID, request.AmountPaise, request.IdempotencyKey); err != nil {
		return nil, err
	}
	result, err := u.repository.WithdrawFunds(ctx, out.FundsOperation{
		UserID: request.UserID, AmountPaise: request.AmountPaise, IdempotencyKey: request.IdempotencyKey,
	})
	if err != nil {
		return nil, err
	}
	return &WalletOperationResult{Wallet: *walletResult(result.Wallet), TransactionID: result.TransactionID}, nil
}

func (u *WalletUseCase) GetBalance(ctx context.Context, request GetBalanceRequest) (*WalletResult, error) {
	if request.UserID == uuid.Nil {
		return nil, ErrUserIDRequired
	}
	wallet, err := u.repository.GetBalance(ctx, request.UserID)
	if err != nil {
		return nil, err
	}
	return walletResult(wallet), nil
}

func (u *WalletUseCase) GetTransactionHistory(ctx context.Context, request GetTransactionHistoryRequest) ([]TransactionResult, error) {
	if request.UserID == uuid.Nil {
		return nil, ErrUserIDRequired
	}
	records, err := u.repository.GetTransactionHistory(ctx, out.TransactionHistoryQuery{
		UserID: request.UserID, Limit: request.Limit, Offset: request.Offset,
	})
	if err != nil {
		return nil, err
	}
	transactions := make([]TransactionResult, 0, len(records))
	for _, record := range records {
		transactions = append(transactions, TransactionResult{
			ID: record.ID, Type: string(record.Type), AmountPaise: record.Amount,
			Status: string(record.Status), IdempotencyKey: record.IdempotencyKey,
			OrderID: record.OrderID, CreatedAt: record.CreatedAt,
		})
	}
	return transactions, nil
}

func (u *WalletUseCase) ReserveFunds(ctx context.Context, request ReserveFundsRequest) (*WalletResult, error) {
	if err := validateOrderFundsRequest(request.UserID, request.OrderID, request.AmountPaise, request.IdempotencyKey); err != nil {
		return nil, err
	}
	wallet, err := u.repository.ReserveFunds(ctx, toFundsOperation(request))
	if err != nil {
		return nil, err
	}
	return walletResult(wallet), nil
}

func (u *WalletUseCase) ReleaseFunds(ctx context.Context, request ReleaseFundsRequest) (*WalletResult, error) {
	if request.UserID == uuid.Nil || request.OrderID == uuid.Nil {
		return nil, ErrInvalidWalletOrOrderID
	}
	if request.AmountPaise <= 0 {
		return nil, ErrInvalidReleaseAmount
	}
	if err := validateOrderFundsRequest(request.UserID, request.OrderID, request.AmountPaise, request.IdempotencyKey); err != nil {
		return nil, err
	}
	wallet, err := u.repository.ReleaseFunds(ctx, toFundsOperation(request))
	if err != nil {
		return nil, err
	}
	return walletResult(wallet), nil
}

func (u *WalletUseCase) SettleFunds(ctx context.Context, request SettleFundsRequest) (*WalletOperationResult, error) {
	if err := validateOrderFundsRequest(request.UserID, request.OrderID, request.AmountPaise, request.IdempotencyKey); err != nil {
		return nil, err
	}
	result, err := u.repository.SettleFunds(ctx, toFundsOperation(request))
	if err != nil {
		return nil, err
	}
	return &WalletOperationResult{Wallet: *walletResult(result.Wallet), TransactionID: result.TransactionID}, nil
}

func validateFundsRequest(userID uuid.UUID, amount int64, key string) error {
	if userID == uuid.Nil {
		return ErrUserIDRequired
	}
	if amount <= 0 {
		return ErrInvalidAmount
	}
	if key == "" {
		return ErrIdempotencyKeyRequired
	}
	return nil
}

func validateOrderFundsRequest(userID, orderID uuid.UUID, amount int64, key string) error {
	if userID == uuid.Nil || orderID == uuid.Nil {
		return ErrInvalidWalletOrOrderID
	}
	return validateFundsRequest(userID, amount, key)
}

func toFundsOperation(request ReserveFundsRequest) out.FundsOperation {
	return out.FundsOperation{
		UserID: request.UserID, OrderID: request.OrderID,
		AmountPaise: request.AmountPaise, IdempotencyKey: request.IdempotencyKey,
	}
}

func walletResult(wallet domain.Wallet) *WalletResult {
	return &WalletResult{
		ID: wallet.ID, UserID: wallet.UserID, Currency: wallet.Currency,
		AvailableBalance: wallet.AvailableBalance, ReservedBalance: wallet.ReservedBalance,
	}
}

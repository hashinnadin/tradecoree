package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/application/port/out"
	"github.com/hashinnadin/TradeCore/services/wallet/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type WalletRepository struct{ db *gorm.DB }

var _ out.WalletRepository = (*WalletRepository)(nil)

func NewWalletRepository(db *gorm.DB) *WalletRepository {
	return &WalletRepository{db: db}
}

func (r *WalletRepository) CreateWallet(ctx context.Context, userID uuid.UUID) (domain.Wallet, error) {
	if err := ctx.Err(); err != nil {
		return domain.Wallet{}, err
	}
	wallet := domain.Wallet{UserID: userID, Currency: "INR"}
	record := walletToRecord(wallet)
	if err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&record).Error; err != nil {
			return fmt.Errorf("create wallet: %w", err)
		}
		return nil
	}); err != nil {
		return domain.Wallet{}, err
	}
	return walletFromRecord(record), nil
}

func (r *WalletRepository) AddFunds(ctx context.Context, operation out.FundsOperation) (out.WalletOperationResult, error) {
	var wallet WalletRecord
	var transactionID uuid.UUID
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockWallet(tx, operation.UserID, &wallet); err != nil {
			return err
		}
		var existing WalletTransactionRecord
		err := tx.Where("wallet_id = ? AND idempotency_key = ?", wallet.ID, operation.IdempotencyKey).First(&existing).Error
		if err == nil {
			if existing.Type != domain.TransactionDeposit || existing.Amount != operation.AmountPaise {
				return domain.ErrIdempotencyKeyConflict
			}
			transactionID = existing.ID
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if wallet.AvailableBalance > maxInt64()-operation.AmountPaise {
			return domain.ErrBalanceOverflow
		}
		wallet.AvailableBalance += operation.AmountPaise
		if err := tx.Model(&WalletRecord{}).Where("id = ?", wallet.ID).Updates(map[string]any{
			"available_balance": wallet.AvailableBalance,
			"updated_at":        gorm.Expr("NOW()"),
		}).Error; err != nil {
			return err
		}
		transaction := transactionToRecord(domain.WalletTransaction{
			WalletID: wallet.ID, Type: domain.TransactionDeposit, Amount: operation.AmountPaise,
			Status: domain.TransactionCompleted, IdempotencyKey: operation.IdempotencyKey,
		})
		if err := tx.Create(&transaction).Error; err != nil {
			return err
		}
		transactionID = transaction.ID
		return tx.First(&wallet, "id = ?", wallet.ID).Error
	})
	if err != nil {
		return out.WalletOperationResult{}, fmt.Errorf("add virtual funds: %w", err)
	}
	return out.WalletOperationResult{Wallet: walletFromRecord(wallet), TransactionID: transactionID}, nil
}

func (r *WalletRepository) WithdrawFunds(ctx context.Context, operation out.FundsOperation) (out.WalletOperationResult, error) {
	var wallet WalletRecord
	var transactionID uuid.UUID
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockWallet(tx, operation.UserID, &wallet); err != nil {
			return err
		}
		var existing WalletTransactionRecord
		err := tx.Where("wallet_id = ? AND idempotency_key = ?", wallet.ID, operation.IdempotencyKey).First(&existing).Error
		if err == nil {
			if existing.Type != domain.TransactionWithdraw || existing.Amount != operation.AmountPaise {
				return domain.ErrIdempotencyKeyConflict
			}
			transactionID = existing.ID
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if wallet.AvailableBalance < operation.AmountPaise {
			return domain.ErrInsufficientBalance
		}
		wallet.AvailableBalance -= operation.AmountPaise
		if err := tx.Model(&WalletRecord{}).Where("id = ?", wallet.ID).Updates(map[string]any{
			"available_balance": wallet.AvailableBalance,
			"updated_at":        gorm.Expr("NOW()"),
		}).Error; err != nil {
			return err
		}
		transaction := transactionToRecord(domain.WalletTransaction{
			WalletID: wallet.ID, Type: domain.TransactionWithdraw, Amount: operation.AmountPaise,
			Status: domain.TransactionCompleted, IdempotencyKey: operation.IdempotencyKey,
		})
		if err := tx.Create(&transaction).Error; err != nil {
			return err
		}
		transactionID = transaction.ID
		return tx.First(&wallet, "id = ?", wallet.ID).Error
	})
	if err != nil {
		return out.WalletOperationResult{}, fmt.Errorf("withdraw virtual funds: %w", err)
	}
	return out.WalletOperationResult{Wallet: walletFromRecord(wallet), TransactionID: transactionID}, nil
}

func (r *WalletRepository) GetBalance(ctx context.Context, userID uuid.UUID) (domain.Wallet, error) {
	var wallet WalletRecord
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).First(&wallet).Error
	if err == nil {
		return walletFromRecord(wallet), nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.Wallet{}, fmt.Errorf("get wallet by user ID: %w", err)
	}

	newWallet := walletToRecord(domain.Wallet{UserID: userID, Currency: "INR"})
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&newWallet).Error; err != nil {
			return err
		}
		return nil
	})
	if err == nil {
		return walletFromRecord(newWallet), nil
	}

	// A concurrent GetBalance may have created the unique user wallet first.
	lookupErr := r.db.WithContext(ctx).Where("user_id = ?", userID).First(&wallet).Error
	if lookupErr == nil {
		return walletFromRecord(wallet), nil
	}
	if !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
		return domain.Wallet{}, fmt.Errorf("create wallet if missing: %w (lookup after create failed: %v)", err, lookupErr)
	}
	return domain.Wallet{}, fmt.Errorf("create wallet if missing: %w (lookup after create failed: %v)", err, lookupErr)
}

func (r *WalletRepository) GetTransactionHistory(ctx context.Context, query out.TransactionHistoryQuery) ([]domain.WalletTransaction, error) {
	var wallet WalletRecord
	if err := r.db.WithContext(ctx).Where("user_id = ?", query.UserID).First(&wallet).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, walletNotFoundError()
		}
		return nil, fmt.Errorf("get wallet by user ID: %w", err)
	}
	limit := query.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	offset := query.Offset
	if offset < 0 {
		offset = 0
	}
	var records []WalletTransactionRecord
	if err := r.db.WithContext(ctx).Where("wallet_id = ?", wallet.ID).
		Order("created_at DESC").Limit(limit).Offset(offset).Find(&records).Error; err != nil {
		return nil, fmt.Errorf("get transaction history: %w", err)
	}
	transactions := make([]domain.WalletTransaction, 0, len(records))
	for _, record := range records {
		transactions = append(transactions, transactionFromRecord(record))
	}
	return transactions, nil
}

func (r *WalletRepository) ReserveFunds(ctx context.Context, operation out.FundsOperation) (domain.Wallet, error) {
	var wallet WalletRecord
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockWallet(tx, operation.UserID, &wallet); err != nil {
			return err
		}
		var existing WalletTransactionRecord
		err := tx.Where("wallet_id = ? AND idempotency_key = ?", wallet.ID, operation.IdempotencyKey).First(&existing).Error
		if err == nil {
			reservation, validReservation := reservationFromRecord(existing)
			if !validReservation || reservation.OrderID != operation.OrderID || reservation.Amount != operation.AmountPaise {
				return domain.ErrIdempotencyKeyConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var priorReservation WalletTransactionRecord
		err = tx.Where("wallet_id = ? AND order_id = ? AND type = ?", wallet.ID, operation.OrderID, domain.TransactionReserve).First(&priorReservation).Error
		if err == nil {
			return domain.ErrDuplicateOrderReservation
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if wallet.AvailableBalance < operation.AmountPaise {
			return domain.ErrInsufficientBalance
		}
		if wallet.ReservedBalance > maxInt64()-operation.AmountPaise {
			return domain.ErrReservedBalanceOverflow
		}
		wallet.AvailableBalance -= operation.AmountPaise
		wallet.ReservedBalance += operation.AmountPaise
		if err := tx.Save(&wallet).Error; err != nil {
			return err
		}
		reservation := domain.WalletReservation{
			WalletID: wallet.ID, OrderID: operation.OrderID,
			Amount: operation.AmountPaise, IdempotencyKey: operation.IdempotencyKey,
		}
		transaction := reservationToRecord(reservation)
		return tx.Create(&transaction).Error
	})
	if err != nil {
		return domain.Wallet{}, fmt.Errorf("reserve funds: %w", mapWalletNotFound(err))
	}
	return walletFromRecord(wallet), nil
}

func (r *WalletRepository) ReleaseFunds(ctx context.Context, operation out.FundsOperation) (domain.Wallet, error) {
	var wallet WalletRecord
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockWallet(tx, operation.UserID, &wallet); err != nil {
			return err
		}
		var existing WalletTransactionRecord
		err := tx.Where("wallet_id = ? AND idempotency_key = ?", wallet.ID, operation.IdempotencyKey).First(&existing).Error
		if err == nil {
			if existing.Type != domain.TransactionRelease || existing.OrderID == nil ||
				*existing.OrderID != operation.OrderID || existing.Amount != operation.AmountPaise {
				return domain.ErrIdempotencyKeyConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		totalReserved, err := sumOrderTransactions(tx, wallet.ID, operation.OrderID,
			[]domain.TransactionType{domain.TransactionReserve}, domain.TransactionCompleted)
		if err != nil {
			return err
		}
		totalConsumed, err := sumOrderTransactions(tx, wallet.ID, operation.OrderID,
			[]domain.TransactionType{domain.TransactionRelease, domain.TransactionSettle}, domain.TransactionCompleted)
		if err != nil {
			return err
		}
		if totalConsumed > totalReserved {
			return domain.ErrReleasedExceedsReservation
		}
		releasable := totalReserved - totalConsumed
		if operation.AmountPaise > releasable {
			return domain.ErrReleaseExceedsReservation
		}
		if wallet.ReservedBalance < operation.AmountPaise {
			return domain.ErrInsufficientReservedFunds
		}
		if wallet.AvailableBalance > maxInt64()-operation.AmountPaise {
			return domain.ErrBalanceOverflow
		}
		wallet.ReservedBalance -= operation.AmountPaise
		wallet.AvailableBalance += operation.AmountPaise
		if err := tx.Model(&WalletRecord{}).Where("id = ?", wallet.ID).Updates(map[string]any{
			"reserved_balance": wallet.ReservedBalance, "available_balance": wallet.AvailableBalance,
			"updated_at": gorm.Expr("NOW()"),
		}).Error; err != nil {
			return err
		}
		orderID := operation.OrderID
		transaction := transactionToRecord(domain.WalletTransaction{
			WalletID: wallet.ID, Type: domain.TransactionRelease, Amount: operation.AmountPaise,
			Status: domain.TransactionCompleted, IdempotencyKey: operation.IdempotencyKey,
			OrderID: &orderID,
		})
		return tx.Create(&transaction).Error
	})
	if err != nil {
		return domain.Wallet{}, fmt.Errorf("release funds: %w", mapWalletNotFound(err))
	}
	return walletFromRecord(wallet), nil
}

func (r *WalletRepository) SettleFunds(ctx context.Context, operation out.FundsOperation) (out.WalletOperationResult, error) {
	var wallet WalletRecord
	var transactionID uuid.UUID
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockWallet(tx, operation.UserID, &wallet); err != nil {
			return err
		}
		var existing WalletTransactionRecord
		err := tx.Where("wallet_id = ? AND idempotency_key = ?", wallet.ID, operation.IdempotencyKey).First(&existing).Error
		if err == nil {
			if existing.Type != domain.TransactionSettle || existing.OrderID == nil ||
				*existing.OrderID != operation.OrderID || existing.Amount != operation.AmountPaise {
				return domain.ErrIdempotencyKeyConflict
			}
			transactionID = existing.ID
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var priorSettlement WalletTransactionRecord
		err = tx.Where("wallet_id = ? AND order_id = ? AND type = ?", wallet.ID, operation.OrderID, domain.TransactionSettle).First(&priorSettlement).Error
		if err == nil {
			return domain.ErrDuplicateSettlement
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		totalReserved, err := sumOrderTransactions(tx, wallet.ID, operation.OrderID,
			[]domain.TransactionType{domain.TransactionReserve}, domain.TransactionCompleted)
		if err != nil {
			return err
		}
		totalConsumed, err := sumOrderTransactions(tx, wallet.ID, operation.OrderID,
			[]domain.TransactionType{domain.TransactionRelease, domain.TransactionSettle}, domain.TransactionCompleted)
		if err != nil {
			return err
		}
		if totalConsumed > totalReserved || operation.AmountPaise > totalReserved-totalConsumed || wallet.ReservedBalance < operation.AmountPaise {
			return domain.ErrInsufficientReservedFunds
		}
		wallet.ReservedBalance -= operation.AmountPaise
		if err := tx.Model(&WalletRecord{}).Where("id = ?", wallet.ID).Updates(map[string]any{
			"reserved_balance": wallet.ReservedBalance, "updated_at": gorm.Expr("NOW()"),
		}).Error; err != nil {
			return err
		}
		orderID := operation.OrderID
		transaction := transactionToRecord(domain.WalletTransaction{
			WalletID: wallet.ID, Type: domain.TransactionSettle, Amount: operation.AmountPaise,
			Status: domain.TransactionCompleted, IdempotencyKey: operation.IdempotencyKey,
			OrderID: &orderID,
		})
		if err := tx.Create(&transaction).Error; err != nil {
			return err
		}
		transactionID = transaction.ID
		return tx.First(&wallet, "id = ?", wallet.ID).Error
	})
	if err != nil {
		return out.WalletOperationResult{}, fmt.Errorf("settle funds: %w", mapWalletNotFound(err))
	}
	return out.WalletOperationResult{Wallet: walletFromRecord(wallet), TransactionID: transactionID}, nil
}

func lockWallet(tx *gorm.DB, userID uuid.UUID, wallet *WalletRecord) error {
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ?", userID).First(wallet).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return walletNotFoundError()
	}
	return err
}

func mapWalletNotFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return walletNotFoundError()
	}
	return err
}

func walletNotFoundError() error {
	return fmt.Errorf("%w: %w", domain.ErrWalletNotFound, gorm.ErrRecordNotFound)
}

func sumOrderTransactions(tx *gorm.DB, walletID, orderID uuid.UUID, types []domain.TransactionType, status domain.TransactionStatus) (int64, error) {
	var total int64
	err := tx.Model(&WalletTransactionRecord{}).
		Where("wallet_id = ? AND order_id = ? AND type IN ? AND status = ?", walletID, orderID, types, status).
		Select("COALESCE(SUM(amount), 0)").Scan(&total).Error
	if err != nil {
		return 0, err
	}
	return total, nil
}

func maxInt64() int64 { return int64(^uint64(0) >> 1) }

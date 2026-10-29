package service

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/model"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/repository"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type WalletService struct {
	db                    *gorm.DB
	walletRepository      *repository.WalletRepository
	transactionRepository *repository.TransactionRepository
}

func NewWalletService(
	db *gorm.DB,
	walletRepository *repository.WalletRepository,
	transactionRepository *repository.TransactionRepository,
) *WalletService {
	return &WalletService{
		db:                    db,
		walletRepository:      walletRepository,
		transactionRepository: transactionRepository,
	}
}

// CreateWallet creates a wallet for an authenticated user.
func (s *WalletService) CreateWallet(
	userID uuid.UUID,
) (*model.Wallet, error) {
	if userID == uuid.Nil {
		return nil, model.ErrUserIDRequired
	}

	var wallet model.Wallet

	err := s.db.Transaction(func(tx *gorm.DB) error {
		wallet = model.Wallet{
			UserID:           userID,
			Currency:         "INR",
			AvailableBalance: 0,
			ReservedBalance:  0,
		}

		if err := tx.Create(&wallet).Error; err != nil {
			return fmt.Errorf("create wallet: %w", err)
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	return &wallet, nil
}

// GetBalance returns the authenticated user's wallet.
func (s *WalletService) GetBalance(
	userID uuid.UUID,
) (*model.Wallet, error) {
	if userID == uuid.Nil {
		return nil, model.ErrUserIDRequired
	}

	return s.walletRepository.GetOrCreateWallet(userID)
}

// AddFunds adds virtual INR funds to the wallet.
func (s *WalletService) AddFunds(
	userID uuid.UUID,
	amount int64,
	idempotencyKey string,
) (*model.Wallet, error) {
	if userID == uuid.Nil {
		return nil, model.ErrUserIDRequired
	}

	if amount <= 0 {
		return nil, model.ErrInvalidAmount
	}

	if idempotencyKey == "" {
		return nil, model.ErrIdempotencyKeyRequired
	}

	var wallet model.Wallet

	err := s.db.Transaction(func(tx *gorm.DB) error {

		// Lock the authenticated user's wallet row.
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ?", userID).
			First(&wallet).Error

		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.ErrWalletNotFound
		}
		if err != nil {
			return err
		}

		// Check idempotency while holding the wallet lock.
		var existing model.WalletTransaction
		err = tx.Where("idempotency_key = ?", idempotencyKey).
			First(&existing).Error

		if err == nil {
			if existing.WalletID != wallet.ID ||
				existing.Type != model.TransactionDeposit ||
				existing.Amount != amount {
				return model.ErrIdempotencyKeyConflict
			}

			return nil
		}

		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// Prevent int64 overflow.
		maxInt64 := int64(^uint64(0) >> 1)
		if wallet.AvailableBalance > maxInt64-amount {
			return model.ErrBalanceOverflow
		}

		wallet.AvailableBalance += amount

		if err := tx.Model(&model.Wallet{}).
			Where("id = ?", wallet.ID).
			Updates(map[string]interface{}{
				"available_balance": wallet.AvailableBalance,
				"updated_at":        gorm.Expr("NOW()"),
			}).Error; err != nil {
			return err
		}

		transaction := model.WalletTransaction{
			WalletID:       wallet.ID,
			Type:           model.TransactionDeposit,
			Amount:         amount,
			Status:         model.TransactionCompleted,
			IdempotencyKey: idempotencyKey,
		}

		if err := tx.Create(&transaction).Error; err != nil {
			return err
		}

		// Keep the returned wallet in sync with the database.
		return tx.First(&wallet, "id = ?", wallet.ID).Error
	})

	if err != nil {
		return nil, fmt.Errorf("add virtual funds: %w", err)
	}

	return &wallet, nil
}

// WithdrawFunds withdraws virtual funds from the wallet.
func (s *WalletService) WithdrawFunds(
	userID uuid.UUID,
	amount int64,
	idempotencyKey string,
) (*model.Wallet, error) {
	if userID == uuid.Nil {
		return nil, model.ErrUserIDRequired
	}

	if amount <= 0 {
		return nil, model.ErrInvalidAmount
	}

	if idempotencyKey == "" {
		return nil, model.ErrIdempotencyKeyRequired
	}

	var wallet model.Wallet

	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Lock the wallet row to prevent concurrent balance updates.
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ?", userID).
			First(&wallet).Error

		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.ErrWalletNotFound
		}
		if err != nil {
			return err
		}

		// Check whether this request was already processed.
		var existing model.WalletTransaction
		err = tx.Where("idempotency_key = ?", idempotencyKey).
			First(&existing).Error

		if err == nil {
			if existing.WalletID != wallet.ID ||
				existing.Type != model.TransactionWithdraw ||
				existing.Amount != amount {
				return model.ErrIdempotencyKeyConflict
			}

			return nil
		}

		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		if wallet.AvailableBalance < amount {
			return model.ErrInsufficientBalance
		}

		wallet.AvailableBalance -= amount

		if err := tx.Model(&model.Wallet{}).
			Where("id = ?", wallet.ID).
			Updates(map[string]interface{}{
				"available_balance": wallet.AvailableBalance,
				"updated_at":        gorm.Expr("NOW()"),
			}).Error; err != nil {
			return err
		}

		transaction := model.WalletTransaction{
			WalletID:       wallet.ID,
			Type:           model.TransactionWithdraw,
			Amount:         amount,
			Status:         model.TransactionCompleted,
			IdempotencyKey: idempotencyKey,
		}

		if err := tx.Create(&transaction).Error; err != nil {
			return err
		}

		return tx.First(&wallet, "id = ?", wallet.ID).Error
	})

	if err != nil {
		return nil, fmt.Errorf("withdraw virtual funds: %w", err)
	}

	return &wallet, nil
}

// GetTransactionHistory returns a user's wallet transaction history.
func (s *WalletService) GetTransactionHistory(
	userID uuid.UUID,
	limit int,
	offset int,
) ([]model.WalletTransaction, error) {
	if userID == uuid.Nil {
		return nil, errors.New("user ID is required")
	}

	wallet, err := s.walletRepository.GetWalletByUserID(userID)
	if err != nil {
		return nil, err
	}

	return s.transactionRepository.GetTransactionsByWalletID(
		wallet.ID,
		limit,
		offset,
	)
}

// ReserveFunds reserves funds for a stock order.
func (s *WalletService) ReserveFunds(
	userID uuid.UUID,
	orderID uuid.UUID,
	amount int64,
	idempotencyKey string,
) (*model.Wallet, error) {
	if userID == uuid.Nil || orderID == uuid.Nil {
		return nil, model.ErrInvalidWalletOrOrderID
	}

	if amount <= 0 {
		return nil, model.ErrInvalidAmount
	}

	if idempotencyKey == "" {
		return nil, model.ErrIdempotencyKeyRequired
	}

	var wallet model.Wallet

	err := s.db.Transaction(func(tx *gorm.DB) error {
		var existing model.WalletTransaction

		err := tx.Where("idempotency_key = ?", idempotencyKey).
			First(&existing).Error

		if err == nil {
			// Verify the request matches the original transaction.
			if existing.Type != model.TransactionReserve ||
				existing.OrderID == nil ||
				*existing.OrderID != orderID ||
				existing.Amount != amount {
				return model.ErrIdempotencyKeyConflict
			}

			// Verify that the transaction belongs to this user's wallet.
			err := tx.Where(
				"id = ? AND user_id = ?",
				existing.WalletID,
				userID,
			).First(&wallet).Error

			if err != nil {
				return model.ErrIdempotencyKeyConflict
			}

			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ?", userID).
			First(&wallet).Error

		if err != nil {
			return err
		}
		if wallet.AvailableBalance < amount {
			return model.ErrInsufficientBalance
		}

		maxInt64 := int64(^uint64(0) >> 1)
		if wallet.ReservedBalance > maxInt64-amount {
			return model.ErrReservedBalanceOverflow
		}

		wallet.AvailableBalance -= amount
		wallet.ReservedBalance += amount
		if err := tx.Save(&wallet).Error; err != nil {
			return err
		}

		orderIDCopy := orderID
		transaction := model.WalletTransaction{
			WalletID:       wallet.ID,
			Type:           model.TransactionReserve,
			Amount:         amount,
			Status:         model.TransactionCompleted,
			IdempotencyKey: idempotencyKey,
			OrderID:        &orderIDCopy,
		}

		return tx.Create(&transaction).Error
	})

	if err != nil {
		return nil, fmt.Errorf("reserve funds: %w", err)
	}

	return &wallet, nil
}

// ReleaseFunds releases part or all of the funds reserved for an order.
func (s *WalletService) ReleaseFunds(
	userID uuid.UUID,
	orderID uuid.UUID,
	amount int64,
	idempotencyKey string,
) (*model.Wallet, error) {
	if userID == uuid.Nil || orderID == uuid.Nil {
		return nil, model.ErrInvalidWalletOrOrderID
	}
	if amount <= 0 {
		return nil, model.ErrInvalidReleaseAmount
	}
	if idempotencyKey == "" {
		return nil, model.ErrIdempotencyKeyRequired
	}

	var wallet model.Wallet

	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Lock this user's wallet before checking or changing balances.
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ?", userID).
			First(&wallet).Error
		if err != nil {
			return err
		}

		// A retry with the same key must not release funds twice.
		var existing model.WalletTransaction
		err = tx.Where("idempotency_key = ?", idempotencyKey).
			First(&existing).Error

		if err == nil {
			if existing.WalletID != wallet.ID ||
				existing.Type != model.TransactionRelease ||
				existing.OrderID == nil ||
				*existing.OrderID != orderID ||
				existing.Amount != amount {
				return model.ErrIdempotencyKeyConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// Total completed reservations for this order.
		var totalReserved int64
		err = tx.Model(&model.WalletTransaction{}).
			Where(
				"wallet_id = ? AND order_id = ? AND type = ? AND status = ?",
				wallet.ID,
				orderID,
				model.TransactionReserve,
				model.TransactionCompleted,
			).
			Select("COALESCE(SUM(amount), 0)").
			Scan(&totalReserved).Error
		if err != nil {
			return err
		}

		// Total completed releases already made for this order.
		var totalReleased int64
		err = tx.Model(&model.WalletTransaction{}).
			Where(
				"wallet_id = ? AND order_id = ? AND type = ? AND status = ?",
				wallet.ID,
				orderID,
				model.TransactionRelease,
				model.TransactionCompleted,
			).
			Select("COALESCE(SUM(amount), 0)").
			Scan(&totalReleased).Error
		if err != nil {
			return err
		}

		if totalReleased > totalReserved {
			return model.ErrReleasedExceedsReservation
		}

		releasable := totalReserved - totalReleased
		if amount > releasable {
			return model.ErrReleaseExceedsReservation
		}
		if wallet.ReservedBalance < amount {
			return model.ErrInsufficientReservedFunds
		}

		maxInt64 := int64(^uint64(0) >> 1)
		if wallet.AvailableBalance > maxInt64-amount {
			return model.ErrBalanceOverflow
		}

		wallet.ReservedBalance -= amount
		wallet.AvailableBalance += amount

		if err := tx.Model(&model.Wallet{}).
			Where("id = ?", wallet.ID).
			Updates(map[string]interface{}{
				"reserved_balance":  wallet.ReservedBalance,
				"available_balance": wallet.AvailableBalance,
				"updated_at":        gorm.Expr("NOW()"),
			}).Error; err != nil {
			return err
		}

		orderIDCopy := orderID
		transaction := model.WalletTransaction{
			WalletID:       wallet.ID,
			Type:           model.TransactionRelease,
			Amount:         amount,
			Status:         model.TransactionCompleted,
			IdempotencyKey: idempotencyKey,
			OrderID:        &orderIDCopy,
		}

		if err := tx.Create(&transaction).Error; err != nil {
			return err
		}

		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("release funds: %w", err)
	}

	return &wallet, nil
}

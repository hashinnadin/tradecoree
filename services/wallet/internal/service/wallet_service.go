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
		return nil, errors.New("user ID is required")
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
		return nil, errors.New("user ID is required")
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
		return nil, errors.New("user ID is required")
	}

	if amount <= 0 {
		return nil, errors.New("amount must be greater than zero")
	}

	if idempotencyKey == "" {
		return nil, errors.New("idempotency key is required")
	}

	var wallet model.Wallet

	err := s.db.Transaction(func(tx *gorm.DB) error {

		// Lock the authenticated user's wallet row.
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ?", userID).
			First(&wallet).Error

		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("wallet not found; create the wallet first")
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
				return errors.New(
					"idempotency key already used for a different request",
				)
			}

			return nil
		}

		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// Prevent int64 overflow.
		maxInt64 := int64(^uint64(0) >> 1)
		if wallet.AvailableBalance > maxInt64-amount {
			return errors.New("wallet balance overflow")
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
		return nil, errors.New("user ID is required")
	}

	if amount <= 0 {
		return nil, errors.New("amount must be greater than zero")
	}

	if idempotencyKey == "" {
		return nil, errors.New("idempotency key is required")
	}

	var wallet model.Wallet

	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Lock the wallet row to prevent concurrent balance updates.
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ?", userID).
			First(&wallet).Error

		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("wallet not found")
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
				return errors.New(
					"idempotency key already used for a different request",
				)
			}

			return nil
		}

		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		if wallet.AvailableBalance < amount {
			return errors.New("insufficient available balance")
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
		return nil, errors.New("user ID and order ID are required")
	}

	if amount <= 0 {
		return nil, errors.New("amount must be greater than zero")
	}

	if idempotencyKey == "" {
		return nil, errors.New("idempotency key is required")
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
				return errors.New(
					"idempotency key already used for a different request",
				)
			}

			// Verify that the transaction belongs to this user's wallet.
			err := tx.Where(
				"id = ? AND user_id = ?",
				existing.WalletID,
				userID,
			).First(&wallet).Error

			if err != nil {
				return errors.New("transaction does not belong to this user")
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
			return errors.New("insufficient available balance")
		}

		maxInt64 := int64(^uint64(0) >> 1)
		if wallet.ReservedBalance > maxInt64-amount {
			return errors.New("reserved balance overflow")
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
		return nil, errors.New("user ID and order ID are required")
	}
	if amount <= 0 {
		return nil, errors.New("release amount must be greater than zero")
	}
	if idempotencyKey == "" {
		return nil, errors.New("idempotency key is required")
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
				return errors.New(
					"idempotency key already used for a different request",
				)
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
			return errors.New("released amount exceeds reserved amount")
		}

		releasable := totalReserved - totalReleased
		if amount > releasable {
			return errors.New("release amount exceeds remaining reservation")
		}
		if wallet.ReservedBalance < amount {
			return errors.New("reserved balance is insufficient")
		}

		maxInt64 := int64(^uint64(0) >> 1)
		if wallet.AvailableBalance > maxInt64-amount {
			return errors.New("available balance overflow")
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

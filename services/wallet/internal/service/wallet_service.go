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
) (*model.Wallet, uuid.UUID, error) {
	if userID == uuid.Nil {
		return nil, uuid.Nil, model.ErrUserIDRequired
	}

	if amount <= 0 {
		return nil, uuid.Nil, model.ErrInvalidAmount
	}

	if idempotencyKey == "" {
		return nil, uuid.Nil, model.ErrIdempotencyKeyRequired
	}

	var wallet model.Wallet
	var transactionID uuid.UUID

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
		err = tx.Where("wallet_id = ? AND idempotency_key = ?", wallet.ID, idempotencyKey).
			First(&existing).Error

		if err == nil {
			if existing.WalletID != wallet.ID ||
				existing.Type != model.TransactionDeposit ||
				existing.Amount != amount {
				return model.ErrIdempotencyKeyConflict
			}

			transactionID = existing.ID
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
		transactionID = transaction.ID

		// Keep the returned wallet in sync with the database.
		return tx.First(&wallet, "id = ?", wallet.ID).Error
	})

	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("add virtual funds: %w", err)
	}

	return &wallet, transactionID, nil
}

// WithdrawFunds withdraws virtual funds from the wallet.
func (s *WalletService) WithdrawFunds(
	userID uuid.UUID,
	amount int64,
	idempotencyKey string,
) (*model.Wallet, uuid.UUID, error) {
	if userID == uuid.Nil {
		return nil, uuid.Nil, model.ErrUserIDRequired
	}

	if amount <= 0 {
		return nil, uuid.Nil, model.ErrInvalidAmount
	}

	if idempotencyKey == "" {
		return nil, uuid.Nil, model.ErrIdempotencyKeyRequired
	}

	var wallet model.Wallet
	var transactionID uuid.UUID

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
		err = tx.Where("wallet_id = ? AND idempotency_key = ?", wallet.ID, idempotencyKey).
			First(&existing).Error

		if err == nil {
			if existing.WalletID != wallet.ID ||
				existing.Type != model.TransactionWithdraw ||
				existing.Amount != amount {
				return model.ErrIdempotencyKeyConflict
			}

			transactionID = existing.ID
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
		transactionID = transaction.ID

		return tx.First(&wallet, "id = ?", wallet.ID).Error
	})

	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("withdraw virtual funds: %w", err)
	}

	return &wallet, transactionID, nil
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
		// Serialize reservations for this wallet before checking idempotency.
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ?", userID).
			First(&wallet).Error

		if err != nil {
			return err
		}

		// Recheck only after the wallet lock, so concurrent retries observe
		// the transaction committed by the first request.
		var existing model.WalletTransaction
		err = tx.Where("wallet_id = ? AND idempotency_key = ?", wallet.ID, idempotencyKey).
			First(&existing).Error
		if err == nil {
			if existing.Type != model.TransactionReserve ||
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

		// An order may only reserve once, even if the caller changes its key.
		var priorReservation model.WalletTransaction
		err = tx.Where("wallet_id = ? AND order_id = ? AND type = ?", wallet.ID, orderID, model.TransactionReserve).
			First(&priorReservation).Error
		if err == nil {
			return model.ErrDuplicateOrderReservation
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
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
		err = tx.Where("wallet_id = ? AND idempotency_key = ?", wallet.ID, idempotencyKey).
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

		// Releases and settlements both consume this order's reservation.
		var totalReleased int64
		err = tx.Model(&model.WalletTransaction{}).
			Where(
				"wallet_id = ? AND order_id = ? AND type IN ? AND status = ?",
				wallet.ID,
				orderID,
				[]model.TransactionType{model.TransactionRelease, model.TransactionSettle},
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

// SettleFunds consumes reserved funds for a completed buy order exactly once.
func (s *WalletService) SettleFunds(
	userID uuid.UUID,
	orderID uuid.UUID,
	amount int64,
	idempotencyKey string,
) (*model.Wallet, uuid.UUID, error) {
	if userID == uuid.Nil || orderID == uuid.Nil {
		return nil, uuid.Nil, model.ErrInvalidWalletOrOrderID
	}
	if amount <= 0 {
		return nil, uuid.Nil, model.ErrInvalidAmount
	}
	if idempotencyKey == "" {
		return nil, uuid.Nil, model.ErrIdempotencyKeyRequired
	}

	var wallet model.Wallet
	var transactionID uuid.UUID
	err := s.db.Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ?", userID).
			First(&wallet).Error
		if err != nil {
			return err
		}

		var existing model.WalletTransaction
		err = tx.Where("wallet_id = ? AND idempotency_key = ?", wallet.ID, idempotencyKey).
			First(&existing).Error
		if err == nil {
			if existing.Type != model.TransactionSettle || existing.OrderID == nil ||
				*existing.OrderID != orderID || existing.Amount != amount {
				return model.ErrIdempotencyKeyConflict
			}
			transactionID = existing.ID
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		var priorSettlement model.WalletTransaction
		err = tx.Where("wallet_id = ? AND order_id = ? AND type = ?", wallet.ID, orderID, model.TransactionSettle).
			First(&priorSettlement).Error
		if err == nil {
			return model.ErrDuplicateSettlement
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		var totalReserved int64
		if err := tx.Model(&model.WalletTransaction{}).
			Where("wallet_id = ? AND order_id = ? AND type = ? AND status = ?", wallet.ID, orderID, model.TransactionReserve, model.TransactionCompleted).
			Select("COALESCE(SUM(amount), 0)").Scan(&totalReserved).Error; err != nil {
			return err
		}
		var totalConsumed int64
		if err := tx.Model(&model.WalletTransaction{}).
			Where("wallet_id = ? AND order_id = ? AND type IN ? AND status = ?", wallet.ID, orderID, []model.TransactionType{model.TransactionRelease, model.TransactionSettle}, model.TransactionCompleted).
			Select("COALESCE(SUM(amount), 0)").Scan(&totalConsumed).Error; err != nil {
			return err
		}
		if totalConsumed > totalReserved || amount > totalReserved-totalConsumed || wallet.ReservedBalance < amount {
			return model.ErrInsufficientReservedFunds
		}

		wallet.ReservedBalance -= amount
		if err := tx.Model(&model.Wallet{}).Where("id = ?", wallet.ID).Updates(map[string]interface{}{
			"reserved_balance": wallet.ReservedBalance,
			"updated_at":       gorm.Expr("NOW()"),
		}).Error; err != nil {
			return err
		}

		orderIDCopy := orderID
		transaction := model.WalletTransaction{
			WalletID: wallet.ID, Type: model.TransactionSettle, Amount: amount,
			Status: model.TransactionCompleted, IdempotencyKey: idempotencyKey, OrderID: &orderIDCopy,
		}
		if err := tx.Create(&transaction).Error; err != nil {
			return err
		}
		transactionID = transaction.ID
		return tx.First(&wallet, "id = ?", wallet.ID).Error
	})
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("settle funds: %w", err)
	}
	return &wallet, transactionID, nil
}

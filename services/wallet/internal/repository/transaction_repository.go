package repository

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/model"
	"gorm.io/gorm"
)

type TransactionRepository struct {
	db *gorm.DB
}

func NewTransactionRepository(db *gorm.DB) *TransactionRepository {
	return &TransactionRepository{
		db: db,
	}
}

// CreateTransaction saves a new wallet transaction.
func (r *TransactionRepository) CreateTransaction(
	transaction *model.WalletTransaction,
) error {
	if transaction == nil {
		return errors.New("transaction cannot be nil")
	}

	if transaction.WalletID == uuid.Nil {
		return errors.New("wallet ID is required")
	}

	if transaction.Amount <= 0 {
		return errors.New("transaction amount must be greater than zero")
	}

	if transaction.IdempotencyKey == "" {
		return errors.New("idempotency key is required")
	}

	if err := r.db.Create(transaction).Error; err != nil {
		return fmt.Errorf("create transaction: %w", err)
	}

	return nil
}

// GetTransactionByID retrieves a transaction by its ID.
func (r *TransactionRepository) GetTransactionByID(
	transactionID uuid.UUID,
) (*model.WalletTransaction, error) {
	if transactionID == uuid.Nil {
		return nil, errors.New("transaction ID is required")
	}

	var transaction model.WalletTransaction

	err := r.db.First(&transaction, "id = ?", transactionID).Error
	if err != nil {
		return nil, fmt.Errorf("get transaction by ID: %w", err)
	}

	return &transaction, nil
}

// GetByIdempotencyKey prevents duplicate transaction processing.
func (r *TransactionRepository) GetByIdempotencyKey(
	key string,
) (*model.WalletTransaction, error) {
	if key == "" {
		return nil, errors.New("idempotency key is required")
	}

	var transaction model.WalletTransaction

	err := r.db.Where("idempotency_key = ?", key).
		First(&transaction).Error

	if err != nil {
		return nil, fmt.Errorf("get transaction by idempotency key: %w", err)
	}

	return &transaction, nil
}

// GetTransactionsByWalletID returns a wallet's transaction history.
func (r *TransactionRepository) GetTransactionsByWalletID(
	walletID uuid.UUID,
	limit int,
	offset int,
) ([]model.WalletTransaction, error) {
	if walletID == uuid.Nil {
		return nil, errors.New("wallet ID is required")
	}

	if limit <= 0 {
		limit = 20
	}

	if limit > 100 {
		limit = 100
	}

	if offset < 0 {
		offset = 0
	}

	var transactions []model.WalletTransaction

	err := r.db.
		Where("wallet_id = ?", walletID).
		Order("created_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&transactions).Error

	if err != nil {
		return nil, fmt.Errorf("get transaction history: %w", err)
	}

	return transactions, nil
}

// UpdateTransactionStatus updates a transaction's status.
func (r *TransactionRepository) UpdateTransactionStatus(
	transactionID uuid.UUID,
	status model.TransactionStatus,
) error {
	if transactionID == uuid.Nil {
		return errors.New("transaction ID is required")
	}

	if status != model.TransactionPending &&
		status != model.TransactionCompleted &&
		status != model.TransactionFailed {
		return errors.New("invalid transaction status")
	}

	result := r.db.Model(&model.WalletTransaction{}).
		Where("id = ?", transactionID).
		Update("status", status)

	if result.Error != nil {
		return fmt.Errorf("update transaction status: %w", result.Error)
	}

	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}

	return nil
}

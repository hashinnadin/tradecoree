package repository

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/model"
	"gorm.io/gorm"
)

type WalletRepository struct {
	db *gorm.DB
}

func NewWalletRepository(db *gorm.DB) *WalletRepository {
	return &WalletRepository{
		db: db,
	}
}

// CreateWallet creates a new wallet for a user.
func (r *WalletRepository) CreateWallet(wallet *model.Wallet) error {
	if wallet == nil {
		return errors.New("wallet cannot be nil")
	}

	if wallet.UserID == uuid.Nil {
		return errors.New("user ID is required")
	}

	if wallet.Currency == "" {
		wallet.Currency = "INR"
	}

	if wallet.AvailableBalance < 0 || wallet.ReservedBalance < 0 {
		return errors.New("wallet balances cannot be negative")
	}

	if err := r.db.Create(wallet).Error; err != nil {
		return fmt.Errorf("create wallet: %w", err)
	}

	return nil
}

// GetWalletByUserID retrieves a wallet using the authenticated user's ID.
func (r *WalletRepository) GetWalletByUserID(
	userID uuid.UUID,
) (*model.Wallet, error) {
	if userID == uuid.Nil {
		return nil, errors.New("user ID is required")
	}

	var wallet model.Wallet

	err := r.db.Where("user_id = ?", userID).First(&wallet).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}

		return nil, fmt.Errorf("get wallet by user ID: %w", err)
	}

	return &wallet, nil
}

// GetWalletByID retrieves a wallet using its wallet ID.
func (r *WalletRepository) GetWalletByID(
	walletID uuid.UUID,
) (*model.Wallet, error) {
	if walletID == uuid.Nil {
		return nil, errors.New("wallet ID is required")
	}

	var wallet model.Wallet

	err := r.db.First(&wallet, "id = ?", walletID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}

		return nil, fmt.Errorf("get wallet by ID: %w", err)
	}

	return &wallet, nil
}

// UpdateWallet saves wallet changes.
func (r *WalletRepository) UpdateWallet(wallet *model.Wallet) error {
	if wallet == nil {
		return errors.New("wallet cannot be nil")
	}

	if wallet.ID == uuid.Nil {
		return errors.New("wallet ID is required")
	}

	if wallet.AvailableBalance < 0 || wallet.ReservedBalance < 0 {
		return errors.New("wallet balances cannot be negative")
	}

	result := r.db.Model(&model.Wallet{}).
		Where("id = ?", wallet.ID).
		Updates(map[string]interface{}{
			"available_balance": wallet.AvailableBalance,
			"reserved_balance":  wallet.ReservedBalance,
			"currency":          wallet.Currency,
		})

	if result.Error != nil {
		return fmt.Errorf("update wallet: %w", result.Error)
	}

	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}

	return nil
}

// GetOrCreateWallet retrieves the user's wallet or creates one if missing.
func (r *WalletRepository) GetOrCreateWallet(
	userID uuid.UUID,
) (*model.Wallet, error) {
	if userID == uuid.Nil {
		return nil, errors.New("user ID is required")
	}

	wallet, err := r.GetWalletByUserID(userID)
	if err == nil {
		return wallet, nil
	}

	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	wallet = &model.Wallet{
		UserID:           userID,
		Currency:         "INR",
		AvailableBalance: 0,
		ReservedBalance:  0,
	}

	err = r.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Create(wallet)
		if result.Error != nil {
			return result.Error
		}

		return nil
	})

	if err != nil {
		// Another request may have created the wallet concurrently.
		existingWallet, findErr := r.GetWalletByUserID(userID)
		if findErr == nil {
			return existingWallet, nil
		}

		return nil, fmt.Errorf("create wallet if missing: %w", err)
	}

	return wallet, nil
}

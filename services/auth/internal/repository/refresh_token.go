package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashinnadin/TradeCore/services/auth/internal/model"
	"gorm.io/gorm"
)

type RefreshTokenRepository struct {
	db *gorm.DB
}

func NewRefreshTokenRepository(db *gorm.DB) *RefreshTokenRepository {
	return &RefreshTokenRepository{
		db: db,
	}
}

func (r *RefreshTokenRepository) Create(
	ctx context.Context,
	token *model.RefreshToken,
) error {
	if err := r.db.WithContext(ctx).Create(token).Error; err != nil {
		return fmt.Errorf("create refresh token: %w", err)
	}

	return nil
}

func (r *RefreshTokenRepository) FindByHash(
	ctx context.Context,
	tokenHash string,
) (*model.RefreshToken, error) {
	var token model.RefreshToken

	err := r.db.WithContext(ctx).
		Where("token_hash = ?", tokenHash).
		First(&token).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}

		return nil, fmt.Errorf("find refresh token: %w", err)
	}

	return &token, nil
}

func (r *RefreshTokenRepository) Revoke(
	ctx context.Context,
	tokenID string,
) error {
	now := time.Now()

	result := r.db.WithContext(ctx).
		Model(&model.RefreshToken{}).
		Where("id = ? AND revoked_at IS NULL", tokenID).
		Update("revoked_at", &now)

	if result.Error != nil {
		return fmt.Errorf("revoke refresh token: %w", result.Error)
	}

	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}

	return nil
}

// Rotate atomically revokes the old token and stores the new token.
// If either operation fails, the transaction rolls back.
func (r *RefreshTokenRepository) Rotate(
	ctx context.Context,
	oldTokenID string,
	newToken *model.RefreshToken,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now()

		// Revoke only a token that is still active and not expired.
		result := tx.Model(&model.RefreshToken{}).
			Where(
				"id = ? AND revoked_at IS NULL AND expires_at > ?",
				oldTokenID,
				now,
			).
			Update("revoked_at", &now)

		if result.Error != nil {
			return fmt.Errorf("revoke old refresh token: %w", result.Error)
		}

		// Prevent the same old token from being rotated twice.
		if result.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}

		// Store the replacement token in the same transaction.
		if err := tx.Create(newToken).Error; err != nil {
			return fmt.Errorf("create replacement refresh token: %w", err)
		}

		return nil
	})
}

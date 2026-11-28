package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashinnadin/TradeCore/services/auth/internal/model"
	"gorm.io/gorm"
)

type UserRepository struct {
	db *gorm.DB
}

func NewUserRepository(db *gorm.DB) *UserRepository {
	return &UserRepository{
		db: db,
	}
}

func (r *UserRepository) FindByEmail(
	ctx context.Context,
	email string,
) (*model.User, error) {
	var user model.User

	err := r.db.WithContext(ctx).
		Where("email = ?", email).
		First(&user).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}

		return nil, fmt.Errorf("find user by email: %w", err)
	}

	return &user, nil
}

// FindByID retrieves a user by UUID.
func (r *UserRepository) FindByID(
	ctx context.Context,
	userID string,
) (*model.User, error) {
	var user model.User

	err := r.db.WithContext(ctx).
		Where("id = ?", userID).
		First(&user).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}

		return nil, fmt.Errorf("find user by ID: %w", err)
	}

	return &user, nil
}

// UpdateProfile changes user-editable profile fields without touching
// credentials or account status.
func (r *UserRepository) UpdateProfile(
	ctx context.Context,
	userID string,
	fullName string,
) (*model.User, error) {
	result := r.db.WithContext(ctx).
		Model(&model.User{}).
		Where("id = ?", userID).
		Update("full_name", fullName)
	if result.Error != nil {
		return nil, fmt.Errorf("update user profile: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return r.FindByID(ctx, userID)
}

// UpdatePassword stores an already-hashed password. Hashing and validation
// belong to the service layer.
func (r *UserRepository) UpdatePassword(
	ctx context.Context,
	userID string,
	passwordHash string,
) error {
	result := r.db.WithContext(ctx).
		Model(&model.User{}).
		Where("id = ?", userID).
		Update("password_hash", passwordHash)
	if result.Error != nil {
		return fmt.Errorf("update user password: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
func (r *UserRepository) Create(
	ctx context.Context,
	user *model.User,
) error {
	if err := r.db.WithContext(ctx).Create(user).Error; err != nil {
		return fmt.Errorf("create user: %w", err)
	}

	return nil
}

// ActivateEmail changes only a pending account to active after code verification.
func (r *UserRepository) ActivateEmail(ctx context.Context, userID string) error {
	result := r.db.WithContext(ctx).
		Model(&model.User{}).
		Where("id = ? AND status = ?", userID, model.UserStatusPendingEmail).
		Update("status", model.UserStatusActive)
	if result.Error != nil {
		return fmt.Errorf("activate email-verified user: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// FindGoogleUserBySubject resolves a Google identity through its stable subject.
func (r *UserRepository) FindGoogleUserBySubject(ctx context.Context, subject string) (*model.User, error) {
	var identity model.GoogleIdentity
	err := r.db.WithContext(ctx).Preload("User").Where("subject = ?", subject).First(&identity).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}
		return nil, fmt.Errorf("find Google identity: %w", err)
	}
	return &identity.User, nil
}

// CreateGoogleUser creates the user and identity atomically. Unique constraints
// on email and subject protect against concurrent duplicate sign-ins.
func (r *UserRepository) CreateGoogleUser(ctx context.Context, user *model.User, subject string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(user).Error; err != nil {
			return fmt.Errorf("create Google user: %w", err)
		}
		identity := &model.GoogleIdentity{UserID: user.ID, Subject: subject}
		if err := tx.Create(identity).Error; err != nil {
			return fmt.Errorf("create Google identity: %w", err)
		}
		return nil
	})
}

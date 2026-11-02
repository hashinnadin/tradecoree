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
func (r *UserRepository) Create(
	ctx context.Context,
	user *model.User,
) error {
	if err := r.db.WithContext(ctx).Create(user).Error; err != nil {
		return fmt.Errorf("create user: %w", err)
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

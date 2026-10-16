package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/auth/internal/model"
	"github.com/hashinnadin/TradeCore/services/auth/internal/repository"
	"gorm.io/gorm"
)

var (
	ErrInvalidInput       = errors.New("invalid registration input")
	ErrEmailExists        = errors.New("email already registered")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrInactiveAccount    = errors.New("account is not active")
)

type AuthService struct {
	users         *repository.UserRepository
	refreshTokens *RefreshTokenService
}

func NewAuthService(
	users *repository.UserRepository,
	refreshTokens *RefreshTokenService,
) *AuthService {
	return &AuthService{
		users:         users,
		refreshTokens: refreshTokens,
	}
}

// Register creates a new user account.
func (s *AuthService) Register(
	ctx context.Context,
	email string,
	password string,
	fullName string,
) (uuid.UUID, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	fullName = strings.TrimSpace(fullName)

	if email == "" || password == "" || fullName == "" {
		return uuid.Nil, ErrInvalidInput
	}

	if len(password) < 10 || len(password) > 72 {
		return uuid.Nil, fmt.Errorf(
			"%w: password must be between 10 and 72 bytes",
			ErrInvalidInput,
		)
	}

	if len(fullName) > 100 {
		return uuid.Nil, fmt.Errorf(
			"%w: full name must not exceed 100 bytes",
			ErrInvalidInput,
		)
	}

	_, err := s.users.FindByEmail(ctx, email)
	if err == nil {
		return uuid.Nil, ErrEmailExists
	}

	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, fmt.Errorf("check existing user: %w", err)
	}

	passwordHash, err := HashPassword(password)
	if err != nil {
		return uuid.Nil, fmt.Errorf("hash password: %w", err)
	}

	user := &model.User{
		ID:           uuid.New(),
		Email:        email,
		FullName:     fullName,
		PasswordHash: passwordHash,
		Status:       "active",
	}

	if err := s.users.Create(ctx, user); err != nil {
		return uuid.Nil, fmt.Errorf("register user: %w", err)
	}

	return user.ID, nil
}

// FindUserByEmail retrieves a user through the repository.
func (s *AuthService) FindUserByEmail(
	ctx context.Context,
	email string,
) (*model.User, error) {
	email = strings.ToLower(strings.TrimSpace(email))

	if email == "" {
		return nil, ErrInvalidInput
	}

	user, err := s.users.FindByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}

		return nil, fmt.Errorf("find user: %w", err)
	}

	return user, nil
}

// FindUserByID retrieves a user by ID.
func (s *AuthService) FindUserByID(
	ctx context.Context,
	userID string,
) (*model.User, error) {
	userID = strings.TrimSpace(userID)

	if userID == "" {
		return nil, ErrInvalidInput
	}

	user, err := s.users.FindByID(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}

		return nil, fmt.Errorf("find user by ID: %w", err)
	}

	return user, nil
}

// Login authenticates a user and generates access and refresh tokens.
func (s *AuthService) Login(
	ctx context.Context,
	email string,
	password string,
	jwtManager *JWTManager,
) (*model.User, string, string, error) {

	email = strings.ToLower(strings.TrimSpace(email))

	if email == "" || password == "" {
		return nil, "", "", ErrInvalidInput
	}

	// Find the user.
	user, err := s.users.FindByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", "", ErrInvalidCredentials
		}

		return nil, "", "", fmt.Errorf("find user: %w", err)
	}

	// Check account status.
	if user.Status != "active" {
		return nil, "", "", ErrInactiveAccount
	}

	// Verify password.
	passwordValid, err := VerifyPassword(password, user.PasswordHash)
	if err != nil {
		return nil, "", "", fmt.Errorf("verify password: %w", err)
	}

	if !passwordValid {
		return nil, "", "", ErrInvalidCredentials
	}

	// Generate access token.
	accessToken, err := jwtManager.GenerateAccessToken(
		user.ID.String(),
		user.Email,
	)
	if err != nil {
		return nil, "", "", fmt.Errorf("generate access token: %w", err)
	}

	// Generate refresh token and store its hash in the database.
	refreshToken, err := s.refreshTokens.Generate(ctx, user.ID)
	if err != nil {
		return nil, "", "", fmt.Errorf("generate refresh token: %w", err)
	}

	return user, accessToken, refreshToken, nil
}

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/auth/internal/model"
	"gorm.io/gorm"
)

var (
	ErrInvalidInput           = errors.New("invalid registration input")
	ErrEmailExists            = errors.New("email already registered")
	ErrInvalidCredentials     = errors.New("invalid email or password")
	ErrInactiveAccount        = errors.New("account is not active")
	ErrGoogleAccountConflict  = errors.New("email belongs to an account without this Google identity")
	ErrInvalidCurrentPassword = errors.New("current password is incorrect")
	ErrPasswordNotSet         = errors.New("password authentication is not enabled for this account")
	ErrUserNotFound           = errors.New("user not found")
)

// UserStore is the persistence boundary used by AuthService. The concrete
// GORM repository is provided by the application composition root.
type UserStore interface {
	FindByEmail(context.Context, string) (*model.User, error)
	FindByID(context.Context, string) (*model.User, error)
	Create(context.Context, *model.User) error
	FindGoogleUserBySubject(context.Context, string) (*model.User, error)
	CreateGoogleUser(context.Context, *model.User, string) error
	UpdateProfile(context.Context, string, string) (*model.User, error)
	UpdatePassword(context.Context, string, string) error
}

type RefreshTokenIssuer interface {
	Generate(context.Context, uuid.UUID) (string, error)
}

type AuthService struct {
	users         UserStore
	refreshTokens RefreshTokenIssuer
}

// GoogleLogin verifies the token, resolves or creates the account by Google's
// stable subject, and returns the same TradeCore token pair as password login.
func (s *AuthService) GoogleLogin(ctx context.Context, rawToken, clientID string, jwtManager *JWTManager) (*model.User, string, string, error) {
	identity, err := VerifyGoogleIDToken(ctx, rawToken, clientID)
	if err != nil {
		return nil, "", "", err
	}

	user, err := s.users.FindGoogleUserBySubject(ctx, identity.Subject)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, "", "", fmt.Errorf("resolve Google account: %w", err)
	}
	if user == nil {
		// Never link based on email alone. Linking requires a separate, authenticated flow.
		_, findErr := s.users.FindByEmail(ctx, identity.Email)
		if findErr == nil {
			return nil, "", "", ErrGoogleAccountConflict
		}
		if !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return nil, "", "", fmt.Errorf("check Google email: %w", findErr)
		}
		name := identity.FullName
		if name == "" || len(name) > 100 {
			name = identity.Email
		}
		user = &model.User{ID: uuid.New(), Email: identity.Email, FullName: name, PasswordHash: nil, Status: "active"}
		if err := s.users.CreateGoogleUser(ctx, user, identity.Subject); err != nil {
			// A simultaneous first sign-in may have inserted the same subject.
			user, findErr = s.users.FindGoogleUserBySubject(ctx, identity.Subject)
			if findErr != nil {
				if byEmail, emailErr := s.users.FindByEmail(ctx, identity.Email); emailErr == nil && byEmail != nil {
					return nil, "", "", ErrGoogleAccountConflict
				}
				return nil, "", "", fmt.Errorf("create Google account: %w", err)
			}
		}
	}
	if user.Status != "active" {
		return nil, "", "", ErrInactiveAccount
	}
	accessToken, err := jwtManager.GenerateAccessToken(user.ID.String(), user.Email)
	if err != nil {
		return nil, "", "", fmt.Errorf("generate access token: %w", err)
	}
	refreshToken, err := s.refreshTokens.Generate(ctx, user.ID)
	if err != nil {
		return nil, "", "", fmt.Errorf("generate refresh token: %w", err)
	}
	return user, accessToken, refreshToken, nil
}

func NewAuthService(
	users UserStore,
	refreshTokens RefreshTokenIssuer,
) *AuthService {
	return &AuthService{
		users:         users,
		refreshTokens: refreshTokens,
	}
}

// GetProfile returns public account fields for the authenticated user.
func (s *AuthService) GetProfile(ctx context.Context, userID string) (*model.User, error) {
	userID = strings.TrimSpace(userID)
	if _, err := uuid.Parse(userID); err != nil {
		return nil, ErrInvalidInput
	}
	user, err := s.users.FindByID(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("get profile: %w", err)
	}
	return user, nil
}

// UpdateProfile updates the user's display name. Email remains the verified
// account identifier until an email verification flow is available.
func (s *AuthService) UpdateProfile(ctx context.Context, userID, fullName string) (*model.User, error) {
	userID = strings.TrimSpace(userID)
	fullName = strings.TrimSpace(fullName)
	if _, err := uuid.Parse(userID); err != nil || fullName == "" || len(fullName) > 100 {
		return nil, ErrInvalidInput
	}
	user, err := s.users.UpdateProfile(ctx, userID, fullName)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("update profile: %w", err)
	}
	return user, nil
}

// ChangePassword verifies the current credential and stores a new Argon2id
// hash. Google-only accounts have no local password to change.
func (s *AuthService) ChangePassword(ctx context.Context, userID, currentPassword, newPassword string) error {
	userID = strings.TrimSpace(userID)
	if _, err := uuid.Parse(userID); err != nil || currentPassword == "" || len(newPassword) < 10 || len(newPassword) > 72 {
		return ErrInvalidInput
	}
	if currentPassword == newPassword {
		return ErrInvalidInput
	}
	user, err := s.users.FindByID(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUserNotFound
		}
		return fmt.Errorf("find user for password change: %w", err)
	}
	if user.Status != "active" {
		return ErrInactiveAccount
	}
	if user.PasswordHash == nil {
		return ErrPasswordNotSet
	}
	valid, err := VerifyPassword(currentPassword, *user.PasswordHash)
	if err != nil {
		return fmt.Errorf("verify current password: %w", err)
	}
	if !valid {
		return ErrInvalidCurrentPassword
	}
	newHash, err := HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash new password: %w", err)
	}
	if err := s.users.UpdatePassword(ctx, userID, newHash); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUserNotFound
		}
		return fmt.Errorf("change password: %w", err)
	}
	return nil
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
		PasswordHash: &passwordHash,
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
	if user.PasswordHash == nil {
		return nil, "", "", ErrInvalidCredentials
	}
	passwordValid, err := VerifyPassword(password, *user.PasswordHash)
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

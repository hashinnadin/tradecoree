package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/auth/internal/model"
	"github.com/hashinnadin/TradeCore/services/auth/internal/repository"
	"gorm.io/gorm"
)

const refreshTokenExpiry = 7 * 24 * time.Hour

var (
	ErrInvalidRefreshToken = errors.New("invalid refresh token")
	ErrExpiredRefreshToken = errors.New("refresh token expired")
	ErrRevokedRefreshToken = errors.New("refresh token revoked")
)

type RefreshTokenService struct {
	repo *repository.RefreshTokenRepository
}

func NewRefreshTokenService(
	repo *repository.RefreshTokenRepository,
) *RefreshTokenService {
	return &RefreshTokenService{
		repo: repo,
	}
}

// Generate creates a random refresh token and stores only its hash.
func (s *RefreshTokenService) Generate(
	ctx context.Context,
	userID uuid.UUID,
) (string, error) {
	if userID == uuid.Nil {
		return "", errors.New("invalid user ID")
	}

	rawToken, err := generateRawRefreshToken()
	if err != nil {
		return "", err
	}

	token := &model.RefreshToken{
		ID:        uuid.New(),
		UserID:    userID,
		TokenHash: hashRefreshToken(rawToken),
		ExpiresAt: time.Now().Add(refreshTokenExpiry),
	}

	if err := s.repo.Create(ctx, token); err != nil {
		return "", fmt.Errorf("store refresh token: %w", err)
	}

	return rawToken, nil
}

// Rotate validates the old token and atomically replaces it.
func (s *RefreshTokenService) Rotate(
	ctx context.Context,
	rawToken string,
) (string, uuid.UUID, error) {
	if rawToken == "" {
		return "", uuid.Nil, ErrInvalidRefreshToken
	}

	oldToken, err := s.repo.FindByHash(
		ctx,
		hashRefreshToken(rawToken),
	)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", uuid.Nil, ErrInvalidRefreshToken
		}

		return "", uuid.Nil, fmt.Errorf("find refresh token: %w", err)
	}

	if oldToken.RevokedAt != nil {
		return "", uuid.Nil, ErrRevokedRefreshToken
	}

	if !oldToken.ExpiresAt.After(time.Now()) {
		return "", uuid.Nil, ErrExpiredRefreshToken
	}

	newRawToken, err := generateRawRefreshToken()
	if err != nil {
		return "", uuid.Nil, err
	}

	newToken := &model.RefreshToken{
		ID:        uuid.New(),
		UserID:    oldToken.UserID,
		TokenHash: hashRefreshToken(newRawToken),
		ExpiresAt: time.Now().Add(refreshTokenExpiry),
	}

	err = s.repo.Rotate(
		ctx,
		oldToken.ID.String(),
		newToken,
	)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", uuid.Nil, ErrInvalidRefreshToken
		}

		return "", uuid.Nil, fmt.Errorf("rotate refresh token: %w", err)
	}

	return newRawToken, oldToken.UserID, nil
}

// Revoke invalidates a refresh token.
func (s *RefreshTokenService) Revoke(
	ctx context.Context,
	rawToken string,
) error {
	if rawToken == "" {
		return ErrInvalidRefreshToken
	}

	token, err := s.repo.FindByHash(
		ctx,
		hashRefreshToken(rawToken),
	)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidRefreshToken
		}

		return fmt.Errorf("find refresh token: %w", err)
	}

	if token.RevokedAt != nil {
		return ErrRevokedRefreshToken
	}

	if !token.ExpiresAt.After(time.Now()) {
		return ErrExpiredRefreshToken
	}

	if err := s.repo.Revoke(ctx, token.ID.String()); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidRefreshToken
		}

		return fmt.Errorf("revoke refresh token: %w", err)
	}

	return nil
}

func generateRawRefreshToken() (string, error) {
	tokenBytes := make([]byte, 32)

	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("generate refresh token: %w", err)
	}

	return hex.EncodeToString(tokenBytes), nil
}

func hashRefreshToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

package middleware

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const blacklistKeyPrefix = "blacklist:access:"

var ErrBlacklistUnavailable = errors.New("access token blacklist unavailable")

// BlacklistStore stores only hashes of revoked access tokens.
type BlacklistStore interface {
	Contains(context.Context, string) (bool, error)
	Add(context.Context, string, time.Duration) error
}

type AccessTokens struct {
	publicKey *rsa.PublicKey
	blacklist BlacklistStore
}

func NewAccessTokens(publicKeyPath string, blacklist BlacklistStore) (*AccessTokens, error) {
	publicBytes, err := os.ReadFile(publicKeyPath)
	if err != nil {
		return nil, fmt.Errorf("read JWT public key: %w", err)
	}
	publicKey, err := jwt.ParseRSAPublicKeyFromPEM(publicBytes)
	if err != nil {
		return nil, fmt.Errorf("parse JWT public key: %w", err)
	}
	if blacklist == nil {
		return nil, errors.New("access token blacklist is required")
	}
	return &AccessTokens{publicKey: publicKey, blacklist: blacklist}, nil
}

func (a *AccessTokens) Validate(tokenString string) (*jwt.RegisteredClaims, error) {
	claims := &jwt.RegisteredClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodRS256 {
			return nil, errors.New("unexpected signing algorithm")
		}
		return a.publicKey, nil
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer("tradecore-auth"), jwt.WithExpirationRequired())
	if err != nil {
		return nil, err
	}
	if token == nil || !token.Valid || claims.ExpiresAt == nil {
		return nil, errors.New("invalid access token")
	}
	return claims, nil
}

func (a *AccessTokens) Revoke(ctx context.Context, tokenString string) error {
	claims, err := a.Validate(tokenString)
	if err != nil {
		return err
	}
	ttl := time.Until(claims.ExpiresAt.Time)
	if ttl <= 0 {
		return jwt.ErrTokenExpired
	}
	if err := a.blacklist.Add(ctx, blacklistKey(tokenString), ttl); err != nil {
		return fmt.Errorf("%w: %v", ErrBlacklistUnavailable, err)
	}
	return nil
}

func (a *AccessTokens) IsRevoked(ctx context.Context, tokenString string) (bool, error) {
	return a.blacklist.Contains(ctx, blacklistKey(tokenString))
}

func blacklistKey(tokenString string) string {
	hash := sha256.Sum256([]byte(tokenString))
	return blacklistKeyPrefix + hex.EncodeToString(hash[:])
}

func BearerToken(header string) (string, error) {
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
		return "", errors.New("authorization header must use Bearer token format")
	}
	return strings.TrimSpace(parts[1]), nil
}

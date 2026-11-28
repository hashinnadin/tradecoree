package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"

	"github.com/hashinnadin/TradeCore/services/auth/internal/repository"
)

var (
	ErrInvalidEmailOTP    = errors.New("email verification code is invalid or expired")
	ErrEmailOTPCooldown   = errors.New("email verification resend cooldown is active")
	ErrEmailOTPResendRate = errors.New("email verification resend limit exceeded")
)

const emailVerificationPurpose = "email_verification"

type OTPStore interface {
	Issue(context.Context, string, string, time.Duration, time.Duration, time.Duration, int) error
	ConsumeIfMatches(context.Context, string, string, int) error
	Delete(context.Context, string) error
}

type VerificationEmailSender interface {
	SendVerificationCode(context.Context, string, string, time.Duration) error
}

type EmailOTPOptions struct {
	HMACKey        []byte
	TTL            time.Duration
	ResendCooldown time.Duration
	ResendWindow   time.Duration
	MaxAttempts    int
	MaxResends     int
}

type EmailOTPService struct {
	store  OTPStore
	sender VerificationEmailSender
	opts   EmailOTPOptions
}

func NewEmailOTPService(
	store OTPStore,
	sender VerificationEmailSender,
	opts EmailOTPOptions,
) (*EmailOTPService, error) {
	if store == nil || sender == nil {
		return nil, errors.New("email OTP store and sender are required")
	}
	if len(opts.HMACKey) < 32 {
		return nil, errors.New("email OTP HMAC key must contain at least 32 bytes")
	}
	if opts.TTL <= 0 || opts.ResendCooldown <= 0 || opts.ResendWindow <= 0 ||
		opts.MaxAttempts <= 0 || opts.MaxResends <= 0 {
		return nil, errors.New("email OTP expiration, limits, and cooldown must be positive")
	}
	opts.HMACKey = append([]byte(nil), opts.HMACKey...)
	return &EmailOTPService{store: store, sender: sender, opts: opts}, nil
}

func (s *EmailOTPService) Issue(ctx context.Context, userID, email string) error {
	code, err := generateEmailOTP()
	if err != nil {
		return fmt.Errorf("generate email verification code: %w", err)
	}
	digest := s.digest(userID, code)
	if err := s.store.Issue(
		ctx,
		userID,
		digest,
		s.opts.TTL,
		s.opts.ResendCooldown,
		s.opts.ResendWindow,
		s.opts.MaxResends,
	); err != nil {
		return translateOTPStoreError(err)
	}

	if err := s.sender.SendVerificationCode(ctx, email, code, s.opts.TTL); err != nil {
		if cleanupErr := s.store.Delete(ctx, userID); cleanupErr != nil {
			return fmt.Errorf("send verification email: %w; remove undelivered challenge: %v", err, cleanupErr)
		}
		return fmt.Errorf("send verification email: %w", err)
	}
	return nil
}

func (s *EmailOTPService) Verify(ctx context.Context, userID, code string) error {
	if len(code) != 6 {
		return ErrInvalidEmailOTP
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return ErrInvalidEmailOTP
		}
	}

	err := s.store.ConsumeIfMatches(ctx, userID, s.digest(userID, code), s.opts.MaxAttempts)
	if err == nil {
		return nil
	}
	return translateOTPStoreError(err)
}

func (s *EmailOTPService) digest(userID, code string) string {
	mac := hmac.New(sha256.New, s.opts.HMACKey)
	_, _ = fmt.Fprintf(mac, "%s\x00%s\x00%s", userID, emailVerificationPurpose, code)
	return hex.EncodeToString(mac.Sum(nil))
}

func generateEmailOTP() (string, error) {
	number, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", number.Int64()), nil
}

func translateOTPStoreError(err error) error {
	switch {
	case errors.Is(err, repository.ErrOTPInvalid):
		return ErrInvalidEmailOTP
	case errors.Is(err, repository.ErrOTPCooldown):
		return ErrEmailOTPCooldown
	case errors.Is(err, repository.ErrOTPResendRateLimit):
		return ErrEmailOTPResendRate
	default:
		return fmt.Errorf("email OTP storage failed: %w", err)
	}
}

func validVerificationEmail(value string) bool {
	if strings.TrimSpace(value) != value || strings.ContainsAny(value, "\r\n") {
		return false
	}
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value
}

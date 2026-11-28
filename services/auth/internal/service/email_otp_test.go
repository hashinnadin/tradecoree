package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/auth/internal/model"
	"github.com/hashinnadin/TradeCore/services/auth/internal/repository"
)

type memoryOTPChallenge struct {
	digest    string
	expiresAt time.Time
	attempts  int
}

type memoryOTPStore struct {
	mu         sync.Mutex
	challenges map[string]memoryOTPChallenge
	cooldowns  map[string]time.Time
	resends    map[string][]time.Time
}

func newMemoryOTPStore() *memoryOTPStore {
	return &memoryOTPStore{
		challenges: make(map[string]memoryOTPChallenge),
		cooldowns:  make(map[string]time.Time),
		resends:    make(map[string][]time.Time),
	}
}

func (s *memoryOTPStore) Issue(
	_ context.Context,
	userID, digest string,
	ttl, cooldown, window time.Duration,
	maxResends int,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.cooldowns[userID].After(now) {
		return repository.ErrOTPCooldown
	}
	remaining := s.resends[userID][:0]
	for _, sent := range s.resends[userID] {
		if sent.Add(window).After(now) {
			remaining = append(remaining, sent)
		}
	}
	if len(remaining) >= maxResends {
		return repository.ErrOTPResendRateLimit
	}
	s.resends[userID] = append(remaining, now)
	s.cooldowns[userID] = now.Add(cooldown)
	s.challenges[userID] = memoryOTPChallenge{digest: digest, expiresAt: now.Add(ttl)}
	return nil
}

func (s *memoryOTPStore) ConsumeIfMatches(
	_ context.Context,
	userID, expectedDigest string,
	maxAttempts int,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	challenge, ok := s.challenges[userID]
	if !ok || !challenge.expiresAt.After(time.Now()) {
		delete(s.challenges, userID)
		return repository.ErrOTPInvalid
	}
	challenge.attempts++
	if challenge.attempts > maxAttempts {
		delete(s.challenges, userID)
		return repository.ErrOTPInvalid
	}
	s.challenges[userID] = challenge
	if hmacEqual(challenge.digest, expectedDigest) {
		delete(s.challenges, userID)
		return nil
	}
	return repository.ErrOTPInvalid
}

func (s *memoryOTPStore) Delete(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.challenges, userID)
	return nil
}

type captureVerificationEmail struct {
	code  string
	count int
	err   error
}

func (s *captureVerificationEmail) SendVerificationCode(
	_ context.Context,
	_, code string,
	_ time.Duration,
) error {
	s.count++
	s.code = code
	return s.err
}

func newTestEmailOTPService(t *testing.T, store *memoryOTPStore, sender *captureVerificationEmail, maxAttempts int) *EmailOTPService {
	t.Helper()
	service, err := NewEmailOTPService(store, sender, EmailOTPOptions{
		HMACKey:        []byte("a-test-secret-key-that-is-at-least-32-bytes-long"),
		TTL:            time.Minute,
		ResendCooldown: time.Second,
		ResendWindow:   time.Hour,
		MaxAttempts:    maxAttempts,
		MaxResends:     5,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestEmailOTPIsBoundToUserAndConsumedOnce(t *testing.T) {
	store := newMemoryOTPStore()
	sender := &captureVerificationEmail{}
	otp := newTestEmailOTPService(t, store, sender, 3)
	const userID = "7e0ec9fe-65d1-4bdb-b3a1-c10a27a2621e"

	if err := otp.Issue(context.Background(), userID, "user@example.com"); err != nil {
		t.Fatal(err)
	}
	if len(sender.code) != 6 {
		t.Fatalf("generated code has %d digits, want 6", len(sender.code))
	}
	if _, err := strconv.Atoi(sender.code); err != nil {
		t.Fatalf("generated code is not numeric: %q", sender.code)
	}
	stored := store.challenges[userID].digest
	if stored == sender.code || len(stored) != 64 {
		t.Fatalf("stored value is not a SHA-256 HMAC digest: %q", stored)
	}
	if stored == otp.digest("another-user", sender.code) {
		t.Fatal("OTP digest must be bound to the user ID")
	}
	if stored == otp.digest(userID, "123456") {
		t.Fatal("OTP digest must be bound to the submitted code")
	}

	wrongCode := "000000"
	if sender.code == wrongCode {
		wrongCode = "000001"
	}
	if err := otp.Verify(context.Background(), userID, wrongCode); !errors.Is(err, ErrInvalidEmailOTP) {
		t.Fatalf("wrong code error = %v, want invalid OTP", err)
	}
	if err := otp.Verify(context.Background(), userID, sender.code); err != nil {
		t.Fatalf("correct code rejected: %v", err)
	}
	if err := otp.Verify(context.Background(), userID, sender.code); !errors.Is(err, ErrInvalidEmailOTP) {
		t.Fatalf("reused code error = %v, want invalid OTP", err)
	}
	if err := otp.Verify(context.Background(), "another-user", sender.code); !errors.Is(err, ErrInvalidEmailOTP) {
		t.Fatalf("code used for another user error = %v, want invalid OTP", err)
	}
}

func TestEmailOTPAttemptLimitAndExpiry(t *testing.T) {
	store := newMemoryOTPStore()
	sender := &captureVerificationEmail{}
	otp := newTestEmailOTPService(t, store, sender, 2)
	const userID = "7e0ec9fe-65d1-4bdb-b3a1-c10a27a2621e"

	if err := otp.Issue(context.Background(), userID, "user@example.com"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := otp.Verify(context.Background(), userID, "999999"); !errors.Is(err, ErrInvalidEmailOTP) {
			t.Fatalf("invalid attempt %d error = %v, want invalid OTP", i+1, err)
		}
	}
	if err := otp.Verify(context.Background(), userID, sender.code); !errors.Is(err, ErrInvalidEmailOTP) {
		t.Fatalf("code after attempt limit error = %v, want invalid OTP", err)
	}

	expiredStore := newMemoryOTPStore()
	expiredSender := &captureVerificationEmail{}
	expiredOTP := newTestEmailOTPService(t, expiredStore, expiredSender, 2)
	expiredOTP.opts.TTL = time.Millisecond
	if err := expiredOTP.Issue(context.Background(), userID, "user@example.com"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := expiredOTP.Verify(context.Background(), userID, expiredSender.code); !errors.Is(err, ErrInvalidEmailOTP) {
		t.Fatalf("expired code error = %v, want invalid OTP", err)
	}
}

func TestEmailOTPClearsUndeliveredChallengeAndHonorsCooldown(t *testing.T) {
	const userID = "7e0ec9fe-65d1-4bdb-b3a1-c10a27a2621e"

	failedStore := newMemoryOTPStore()
	failedSender := &captureVerificationEmail{err: fmt.Errorf("SMTP unavailable")}
	failedOTP := newTestEmailOTPService(t, failedStore, failedSender, 3)
	if err := failedOTP.Issue(context.Background(), userID, "user@example.com"); err == nil {
		t.Fatal("expected email delivery failure")
	}
	if _, exists := failedStore.challenges[userID]; exists {
		t.Fatal("undelivered OTP challenge was not removed")
	}

	store := newMemoryOTPStore()
	sender := &captureVerificationEmail{}
	otp := newTestEmailOTPService(t, store, sender, 3)
	if err := otp.Issue(context.Background(), userID, "user@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := otp.Issue(context.Background(), userID, "user@example.com"); !errors.Is(err, ErrEmailOTPCooldown) {
		t.Fatalf("second issue error = %v, want cooldown", err)
	}
	if sender.count != 1 {
		t.Fatalf("sent %d emails during cooldown, want 1", sender.count)
	}
}

func TestRegistrationRemainsInactiveUntilEmailOTPIsVerified(t *testing.T) {
	store := &profileUserStore{}
	otpStore := newMemoryOTPStore()
	sender := &captureVerificationEmail{}
	otp := newTestEmailOTPService(t, otpStore, sender, 3)
	auth := NewAuthService(store, nil, otp)
	const password = "StrongRegistrationPassword1!"

	userID, err := auth.Register(context.Background(), "person@example.com", password, "Person")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if store.user.Status != "pending_email" {
		t.Fatalf("new account status = %q, want pending_email", store.user.Status)
	}
	if _, _, _, err := auth.Login(context.Background(), "person@example.com", "wrong-password", nil); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unverified account with wrong password error = %v, want invalid credentials", err)
	}
	if _, _, _, err := auth.Login(context.Background(), "person@example.com", password, nil); !errors.Is(err, ErrEmailNotVerified) {
		t.Fatalf("unverified account login error = %v, want email verification required", err)
	}
	if err := auth.VerifyEmail(context.Background(), userID.String(), sender.code); err != nil {
		t.Fatalf("VerifyEmail: %v", err)
	}
	if store.user.Status != "active" {
		t.Fatalf("verified account status = %q, want active", store.user.Status)
	}
	if err := auth.VerifyEmail(context.Background(), userID.String(), sender.code); !errors.Is(err, ErrInvalidEmailOTP) {
		t.Fatalf("reused verification error = %v, want invalid OTP", err)
	}
}

func TestResendEmailOTPDeliversAgainWithCooldownAndRateLimit(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	store := &profileUserStore{user: &model.User{
		ID: userID, Email: "person@example.com", Status: model.UserStatusPendingEmail,
	}}
	otpStore := newMemoryOTPStore()
	sender := &captureVerificationEmail{}
	otp, err := NewEmailOTPService(otpStore, sender, EmailOTPOptions{
		HMACKey:        []byte("a-test-secret-key-that-is-at-least-32-bytes-long"),
		TTL:            time.Minute,
		ResendCooldown: time.Millisecond,
		ResendWindow:   time.Hour,
		MaxAttempts:    3,
		MaxResends:     2,
	})
	if err != nil {
		t.Fatal(err)
	}
	auth := NewAuthService(store, nil, otp)
	if err := auth.ResendEmailOTP(ctx, userID.String()); err != nil {
		t.Fatalf("initial resend: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := auth.ResendEmailOTP(ctx, userID.String()); err != nil {
		t.Fatalf("resend after cooldown: %v", err)
	}
	if sender.count != 2 {
		t.Fatalf("verification emails sent = %d, want 2", sender.count)
	}
	if err := auth.ResendEmailOTP(ctx, userID.String()); !errors.Is(err, ErrEmailOTPCooldown) {
		t.Fatalf("immediate resend error = %v, want cooldown", err)
	}
	if sender.count != 2 {
		t.Fatalf("cooldown sent another email; count = %d", sender.count)
	}
	if err := auth.VerifyEmail(ctx, userID.String(), sender.code); err != nil {
		t.Fatalf("verify resent OTP: %v", err)
	}
	if store.user.Status != model.UserStatusActive {
		t.Fatalf("verified account status = %q, want active", store.user.Status)
	}

	rateStore := &profileUserStore{user: &model.User{
		ID: uuid.New(), Email: "limited@example.com", Status: model.UserStatusPendingEmail,
	}}
	rateSender := &captureVerificationEmail{}
	rateOTP, err := NewEmailOTPService(newMemoryOTPStore(), rateSender, EmailOTPOptions{
		HMACKey:        []byte("a-test-secret-key-that-is-at-least-32-bytes-long"),
		TTL:            time.Minute,
		ResendCooldown: time.Millisecond,
		ResendWindow:   time.Hour,
		MaxAttempts:    3,
		MaxResends:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	rateAuth := NewAuthService(rateStore, nil, rateOTP)
	if err := rateAuth.ResendEmailOTP(ctx, rateStore.user.ID.String()); err != nil {
		t.Fatalf("initial rate-limited resend: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := rateAuth.ResendEmailOTP(ctx, rateStore.user.ID.String()); !errors.Is(err, ErrEmailOTPResendRate) {
		t.Fatalf("resend past rate limit error = %v, want rate limited", err)
	}
	if rateSender.count != 1 {
		t.Fatalf("rate-limited resend sent another email; count = %d", rateSender.count)
	}
}

func hmacEqual(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	var different byte
	for i := range left {
		different |= left[i] ^ right[i]
	}
	return different == 0
}

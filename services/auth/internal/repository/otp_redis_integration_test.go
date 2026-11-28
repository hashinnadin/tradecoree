package repository

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestRedisOTPStoreAtomicConsumeAndLimits(t *testing.T) {
	addr := os.Getenv("AUTH_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set AUTH_TEST_REDIS_ADDR to run Redis integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: addr, Password: os.Getenv("AUTH_TEST_REDIS_PASSWORD")})
	defer client.Close()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatalf("connect to test Redis: %v", err)
	}

	store := NewRedisOTPStore(client)
	userID := uuid.NewString()
	keys := otpKeys(userID)
	defer client.Del(context.Background(), keys.challenge, keys.attempts, keys.cooldown, keys.resends)

	const digest = "d1f6b8a5d739df8a3c4f07c0c77e9db53d05e39490c34418e732cb90f2e8b183"
	if err := store.Issue(ctx, userID, digest, time.Minute, time.Minute, time.Hour, 5); err != nil {
		t.Fatalf("issue OTP: %v", err)
	}
	if err := store.Issue(ctx, userID, digest, time.Minute, time.Minute, time.Hour, 5); !errors.Is(err, ErrOTPCooldown) {
		t.Fatalf("resend during cooldown error = %v, want cooldown", err)
	}

	var successes atomic.Int32
	var workers sync.WaitGroup
	for i := 0; i < 16; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if err := store.ConsumeIfMatches(ctx, userID, digest, 100); err == nil {
				successes.Add(1)
			}
		}()
	}
	workers.Wait()
	if got := successes.Load(); got != 1 {
		t.Fatalf("successful concurrent OTP consumes = %d, want 1", got)
	}

	attemptUserID := uuid.NewString()
	attemptKeys := otpKeys(attemptUserID)
	defer client.Del(context.Background(), attemptKeys.challenge, attemptKeys.attempts, attemptKeys.cooldown, attemptKeys.resends)
	if err := store.Issue(ctx, attemptUserID, digest, time.Minute, time.Millisecond, time.Hour, 5); err != nil {
		t.Fatalf("issue attempt-limit OTP: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := store.ConsumeIfMatches(ctx, attemptUserID, "incorrect-digest", 2); !errors.Is(err, ErrOTPInvalid) {
			t.Fatalf("wrong OTP attempt %d error = %v, want invalid", i+1, err)
		}
	}
	if err := store.ConsumeIfMatches(ctx, attemptUserID, digest, 2); !errors.Is(err, ErrOTPInvalid) {
		t.Fatalf("OTP after attempt limit error = %v, want invalid", err)
	}

	rateUserID := uuid.NewString()
	rateKeys := otpKeys(rateUserID)
	defer client.Del(context.Background(), rateKeys.challenge, rateKeys.attempts, rateKeys.cooldown, rateKeys.resends)
	if err := store.Issue(ctx, rateUserID, digest, time.Minute, time.Millisecond, time.Hour, 1); err != nil {
		t.Fatalf("issue rate-limited OTP: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := store.Issue(ctx, rateUserID, digest, time.Minute, time.Millisecond, time.Hour, 1); !errors.Is(err, ErrOTPResendRateLimit) {
		t.Fatalf("resend after rate limit error = %v, want rate limited", err)
	}

	expiredUserID := uuid.NewString()
	expiredKeys := otpKeys(expiredUserID)
	defer client.Del(context.Background(), expiredKeys.challenge, expiredKeys.attempts, expiredKeys.cooldown, expiredKeys.resends)
	if err := store.Issue(ctx, expiredUserID, digest, 20*time.Millisecond, time.Millisecond, time.Hour, 5); err != nil {
		t.Fatalf("issue expiring OTP: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	if err := store.ConsumeIfMatches(ctx, expiredUserID, digest, 5); !errors.Is(err, ErrOTPInvalid) {
		t.Fatalf("expired OTP error = %v, want invalid", err)
	}
}

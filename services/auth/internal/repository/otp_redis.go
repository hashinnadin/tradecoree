package repository

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

var (
	ErrOTPInvalid         = errors.New("OTP is invalid or expired")
	ErrOTPCooldown        = errors.New("OTP resend cooldown is active")
	ErrOTPResendRateLimit = errors.New("OTP resend rate limit exceeded")
)

const otpKeyPrefix = "auth:email-otp:"

type RedisOTPStore struct {
	client redis.UniversalClient
}

func NewRedisOTPStore(client redis.UniversalClient) *RedisOTPStore {
	return &RedisOTPStore{client: client}
}

var issueOTP = redis.NewScript(`
if redis.call("EXISTS", KEYS[2]) == 1 then
  return 1
end
local sent = tonumber(redis.call("GET", KEYS[3]) or "0")
if sent >= tonumber(ARGV[5]) then
  return 2
end
local cooldown = redis.call("SET", KEYS[2], "1", "PX", ARGV[3], "NX")
if not cooldown then
  return 1
end
local count = redis.call("INCR", KEYS[3])
if count == 1 then
  redis.call("PEXPIRE", KEYS[3], ARGV[4])
end
redis.call("SET", KEYS[1], ARGV[1], "PX", ARGV[2])
redis.call("DEL", KEYS[4])
return 0
`)

var recordOTPAttempt = redis.NewScript(`
local digest = redis.call("GET", KEYS[1])
if not digest then
  return false
end
local ttl = redis.call("PTTL", KEYS[1])
local attempts = redis.call("INCR", KEYS[2])
if attempts == 1 then
  redis.call("PEXPIRE", KEYS[2], ttl)
end
if attempts > tonumber(ARGV[1]) then
  redis.call("DEL", KEYS[1], KEYS[2])
  return -1
end
return digest
`)

func (s *RedisOTPStore) Issue(
	ctx context.Context,
	userID string,
	digest string,
	ttl time.Duration,
	cooldown time.Duration,
	window time.Duration,
	maxResends int,
) error {
	keys := otpKeys(userID)
	result, err := issueOTP.Run(
		ctx,
		s.client,
		[]string{keys.challenge, keys.cooldown, keys.resends, keys.attempts},
		digest,
		milliseconds(ttl),
		milliseconds(cooldown),
		milliseconds(window),
		maxResends,
	).Int()
	if err != nil {
		return fmt.Errorf("store email OTP: %w", err)
	}
	switch result {
	case 0:
		return nil
	case 1:
		return ErrOTPCooldown
	case 2:
		return ErrOTPResendRateLimit
	default:
		return fmt.Errorf("store email OTP: unexpected Redis result %d", result)
	}
}

func (s *RedisOTPStore) ConsumeIfMatches(
	ctx context.Context,
	userID string,
	expectedDigest string,
	maxAttempts int,
) error {
	keys := otpKeys(userID)
	result, err := recordOTPAttempt.Run(
		ctx,
		s.client,
		[]string{keys.challenge, keys.attempts},
		maxAttempts,
	).Result()
	if err != nil {
		return fmt.Errorf("record email OTP verification attempt: %w", err)
	}
	digest, ok := result.(string)
	if !ok {
		return ErrOTPInvalid
	}
	if subtle.ConstantTimeCompare([]byte(digest), []byte(expectedDigest)) != 1 {
		return ErrOTPInvalid
	}

	err = s.client.Watch(ctx, func(tx *redis.Tx) error {
		currentDigest, err := tx.Get(ctx, keys.challenge).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				return ErrOTPInvalid
			}
			return fmt.Errorf("read email OTP challenge: %w", err)
		}
		if subtle.ConstantTimeCompare([]byte(currentDigest), []byte(expectedDigest)) != 1 {
			return ErrOTPInvalid
		}

		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Del(ctx, keys.challenge, keys.attempts)
			return nil
		})
		if errors.Is(err, redis.TxFailedErr) {
			return ErrOTPInvalid
		}
		if err != nil {
			return fmt.Errorf("consume email OTP challenge: %w", err)
		}
		return nil
	}, keys.challenge)
	if errors.Is(err, redis.TxFailedErr) {
		return ErrOTPInvalid
	}
	if err != nil {
		return err
	}
	return nil
}

func (s *RedisOTPStore) Delete(ctx context.Context, userID string) error {
	keys := otpKeys(userID)
	if err := s.client.Del(ctx, keys.challenge, keys.attempts).Err(); err != nil {
		return fmt.Errorf("delete email OTP challenge: %w", err)
	}
	return nil
}

type otpRedisKeys struct {
	challenge string
	attempts  string
	cooldown  string
	resends   string
}

func otpKeys(userID string) otpRedisKeys {
	base := otpKeyPrefix + "{" + userID + "}:email_verification:"
	return otpRedisKeys{
		challenge: base + "challenge",
		attempts:  base + "attempts",
		cooldown:  base + "resend_cooldown",
		resends:   base + "resend_window",
	}
}

func milliseconds(duration time.Duration) int64 {
	millis := duration.Milliseconds()
	if millis < 1 {
		return 1
	}
	return millis
}

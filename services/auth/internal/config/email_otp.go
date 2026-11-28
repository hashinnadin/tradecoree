package config

import (
	"fmt"
	"net"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"
)

type EmailOTPConfig struct {
	RedisAddr      string
	RedisPassword  string
	HMACKey        []byte
	TTL            time.Duration
	ResendCooldown time.Duration
	ResendWindow   time.Duration
	MaxAttempts    int
	MaxResends     int
	SMTPHost       string
	SMTPPort       string
	SMTPUsername   string
	SMTPPassword   string
	SMTPFrom       string
	SMTPTimeout    time.Duration
}

func LoadEmailOTPConfig() (EmailOTPConfig, error) {
	redisAddr := strings.TrimSpace(os.Getenv("REDIS_ADDR"))
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}
	if _, _, err := net.SplitHostPort(redisAddr); err != nil {
		return EmailOTPConfig{}, fmt.Errorf("REDIS_ADDR must be host:port: %w", err)
	}

	hmacKey := []byte(os.Getenv("EMAIL_OTP_HMAC_KEY"))
	if len(hmacKey) < 32 {
		return EmailOTPConfig{}, fmt.Errorf("EMAIL_OTP_HMAC_KEY must contain at least 32 bytes")
	}

	host := strings.TrimSpace(os.Getenv("SMTP_HOST"))
	port := strings.TrimSpace(os.Getenv("SMTP_PORT"))
	from := strings.TrimSpace(os.Getenv("SMTP_FROM"))
	if host == "" {
		return EmailOTPConfig{}, fmt.Errorf("SMTP_HOST is required")
	}
	if port == "" {
		port = "587"
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return EmailOTPConfig{}, fmt.Errorf("SMTP_PORT must be between 1 and 65535")
	}
	if !validMailbox(from) {
		return EmailOTPConfig{}, fmt.Errorf("SMTP_FROM must be a valid email address")
	}

	username := os.Getenv("SMTP_USERNAME")
	password := os.Getenv("SMTP_PASSWORD")
	if (username == "") != (password == "") {
		return EmailOTPConfig{}, fmt.Errorf("SMTP_USERNAME and SMTP_PASSWORD must be configured together")
	}

	ttl, err := durationEnv("EMAIL_OTP_TTL", 10*time.Minute)
	if err != nil || ttl <= 0 {
		return EmailOTPConfig{}, fmt.Errorf("EMAIL_OTP_TTL must be a positive duration")
	}
	cooldown, err := durationEnv("EMAIL_OTP_RESEND_COOLDOWN", time.Minute)
	if err != nil || cooldown <= 0 {
		return EmailOTPConfig{}, fmt.Errorf("EMAIL_OTP_RESEND_COOLDOWN must be a positive duration")
	}
	window, err := durationEnv("EMAIL_OTP_RESEND_WINDOW", time.Hour)
	if err != nil || window <= 0 {
		return EmailOTPConfig{}, fmt.Errorf("EMAIL_OTP_RESEND_WINDOW must be a positive duration")
	}
	timeout, err := durationEnv("SMTP_TIMEOUT", 10*time.Second)
	if err != nil || timeout <= 0 {
		return EmailOTPConfig{}, fmt.Errorf("SMTP_TIMEOUT must be a positive duration")
	}
	maxAttempts, err := positiveIntEnv("EMAIL_OTP_MAX_ATTEMPTS", 5)
	if err != nil {
		return EmailOTPConfig{}, err
	}
	maxResends, err := positiveIntEnv("EMAIL_OTP_MAX_RESENDS_PER_WINDOW", 5)
	if err != nil {
		return EmailOTPConfig{}, err
	}

	return EmailOTPConfig{
		RedisAddr:      redisAddr,
		RedisPassword:  os.Getenv("REDIS_PASSWORD"),
		HMACKey:        hmacKey,
		TTL:            ttl,
		ResendCooldown: cooldown,
		ResendWindow:   window,
		MaxAttempts:    maxAttempts,
		MaxResends:     maxResends,
		SMTPHost:       host,
		SMTPPort:       port,
		SMTPUsername:   username,
		SMTPPassword:   password,
		SMTPFrom:       from,
		SMTPTimeout:    timeout,
	}, nil
}

func durationEnv(name string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a valid duration: %w", name, err)
	}
	return duration, nil
}

func positiveIntEnv(name string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	number, err := strconv.Atoi(value)
	if err != nil || number <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return number, nil
}

func validMailbox(value string) bool {
	if strings.TrimSpace(value) != value || strings.ContainsAny(value, "\r\n") {
		return false
	}
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value
}

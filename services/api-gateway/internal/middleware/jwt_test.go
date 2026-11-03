package middleware

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
)

type memoryBlacklist struct {
	items map[string]time.Time
	err   error
}

func TestRedisBlacklistEntryExpires(t *testing.T) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		t.Skip("set REDIS_ADDR to run Redis TTL integration test")
	}
	client := redis.NewClient(&redis.Options{Addr: addr, Password: os.Getenv("REDIS_PASSWORD")})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	store := NewRedisBlacklist(client)
	key := "blacklist:access:test-expiry"
	if err := store.Add(ctx, key, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Del(ctx, key).Err() })
	time.Sleep(150 * time.Millisecond)
	exists, err := store.Contains(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("expired Redis blacklist entry still exists")
	}
}

func (m *memoryBlacklist) Contains(_ context.Context, key string) (bool, error) {
	if m.err != nil {
		return false, m.err
	}
	expiresAt, ok := m.items[key]
	if ok && !expiresAt.After(time.Now()) {
		delete(m.items, key)
		ok = false
	}
	return ok, nil
}
func (m *memoryBlacklist) Add(_ context.Context, key string, ttl time.Duration) error {
	if m.err != nil {
		return m.err
	}
	m.items[key] = time.Now().Add(ttl)
	return nil
}

func TestAccessTokenBlacklist(t *testing.T) {
	gin.SetMode(gin.TestMode)
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	store := &memoryBlacklist{items: make(map[string]time.Time)}
	a := &AccessTokens{publicKey: &privateKey.PublicKey, blacklist: store}
	first := signedTestToken(t, privateKey, "device-one", time.Now().Add(time.Minute))
	second := signedTestToken(t, privateKey, "device-two", time.Now().Add(time.Minute))
	h := JWTAuthMiddleware(a)
	router := gin.New()
	router.GET("/protected", h, func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := func(token string) int {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	if got := request(first); got != http.StatusNoContent {
		t.Fatalf("before logout status = %d", got)
	}
	if err := a.Revoke(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if got := request(first); got != http.StatusUnauthorized {
		t.Fatalf("revoked status = %d", got)
	}
	if got := request(second); got != http.StatusNoContent {
		t.Fatalf("other device status = %d", got)
	}
	if got := request("not-a-jwt"); got != http.StatusUnauthorized {
		t.Fatalf("invalid JWT status = %d", got)
	}
	if got := store.items[blacklistKey(first)]; time.Until(got) <= 0 || time.Until(got) > time.Minute {
		t.Fatalf("blacklist TTL incorrect: %v", time.Until(got))
	}
	store.items[blacklistKey(second)] = time.Now().Add(-time.Second)
	if revoked, err := a.IsRevoked(context.Background(), second); err != nil || revoked {
		t.Fatalf("expired entry remains: revoked=%v err=%v", revoked, err)
	}
	store.err = errors.New("redis unavailable")
	if got := request(second); got != http.StatusServiceUnavailable {
		t.Fatalf("Redis failure status = %d", got)
	}
}

func signedTestToken(t *testing.T, key *rsa.PrivateKey, subject string, expiry time.Time) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Subject: subject, Issuer: "tradecore-auth", ExpiresAt: jwt.NewNumericDate(expiry),
	})
	value, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

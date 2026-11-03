package handler

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/auth/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestAuthenticatedUserIDRequiresValidBearerJWT(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	privatePath := filepath.Join(dir, "private.pem")
	publicPath := filepath.Join(dir, "public.pem")
	if err := os.WriteFile(privatePath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(publicPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: x509.MarshalPKCS1PublicKey(&key.PublicKey)}), 0600); err != nil {
		t.Fatal(err)
	}
	manager, err := service.NewJWTManager(privatePath, publicPath, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	userID := uuid.New().String()
	token, err := manager.GenerateAccessToken(userID, "user@example.com")
	if err != nil {
		t.Fatal(err)
	}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+token))
	got, err := authenticatedUserID(ctx, manager)
	if err != nil {
		t.Fatalf("valid bearer token rejected: %v", err)
	}
	if got != userID {
		t.Fatalf("user ID = %q, want %q", got, userID)
	}

	spoofed := metadata.NewIncomingContext(context.Background(), metadata.Pairs("user-id", uuid.New().String()))
	if _, err := authenticatedUserID(spoofed, manager); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("user-id-only metadata error = %v, want Unauthenticated", err)
	}
	invalid := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer invalid"))
	if _, err := authenticatedUserID(invalid, manager); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("invalid token error = %v, want Unauthenticated", err)
	}
}

package service

import (
	"context"
	"errors"
	"testing"
)

func TestVerifyGoogleIDTokenRequiresTokenAndAudience(t *testing.T) {
	tests := []struct{ name, token, audience string }{
		{name: "missing token", audience: "client-id"},
		{name: "missing audience", token: "token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := VerifyGoogleIDToken(context.Background(), tt.token, tt.audience)
			if !errors.Is(err, ErrInvalidGoogleToken) {
				t.Fatalf("expected ErrInvalidGoogleToken, got %v", err)
			}
		})
	}
}

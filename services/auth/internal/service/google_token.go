package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/api/idtoken"
)

var ErrInvalidGoogleToken = errors.New("invalid Google ID token")

// GoogleIdentity contains only claims read from a cryptographically verified token.
type GoogleIdentity struct {
	Subject  string
	Email    string
	FullName string
}

// VerifyGoogleIDToken checks Google's signature, issuer, audience, and expiry.
// Email is trusted only after the verified email_verified claim is true.
func VerifyGoogleIDToken(ctx context.Context, rawToken, clientID string) (*GoogleIdentity, error) {
	if strings.TrimSpace(rawToken) == "" || strings.TrimSpace(clientID) == "" {
		return nil, ErrInvalidGoogleToken
	}

	payload, err := idtoken.Validate(ctx, rawToken, clientID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidGoogleToken, err)
	}

	verified, ok := payload.Claims["email_verified"].(bool)
	if !ok || !verified {
		return nil, ErrInvalidGoogleToken
	}

	subject, _ := payload.Claims["sub"].(string)
	email, _ := payload.Claims["email"].(string)
	name, _ := payload.Claims["name"].(string)
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(email) == "" || len(email) > 255 {
		return nil, ErrInvalidGoogleToken
	}

	return &GoogleIdentity{Subject: subject, Email: strings.ToLower(strings.TrimSpace(email)), FullName: strings.TrimSpace(name)}, nil
}

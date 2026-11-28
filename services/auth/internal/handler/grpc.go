package handler

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	authv1 "github.com/hashinnadin/TradeCore/services/auth/gen/auth/v1"
	"github.com/hashinnadin/TradeCore/services/auth/internal/model"
	"github.com/hashinnadin/TradeCore/services/auth/internal/service"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type AuthGRPCServer struct {
	authv1.UnimplementedAuthServiceServer
	authService         *service.AuthService
	refreshTokenService *service.RefreshTokenService
	jwtManager          *service.JWTManager
	googleClientID      string
}

func NewAuthGRPCServer(
	authService *service.AuthService,
	refreshTokenService *service.RefreshTokenService,
	jwtManager *service.JWTManager,
	googleClientID string,
) *AuthGRPCServer {
	return &AuthGRPCServer{
		authService:         authService,
		refreshTokenService: refreshTokenService,
		jwtManager:          jwtManager,
		googleClientID:      googleClientID,
	}
}

func authenticatedUserID(ctx context.Context, jwtManager *service.JWTManager) (string, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", status.Error(codes.Unauthenticated, "missing authentication metadata")
	}
	values := md.Get("authorization")
	if len(values) == 0 {
		return "", status.Error(codes.Unauthenticated, "missing access token")
	}
	parts := strings.SplitN(strings.TrimSpace(values[0]), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
		return "", status.Error(codes.Unauthenticated, "invalid access token")
	}
	claims, err := jwtManager.VerifyAccessToken(strings.TrimSpace(parts[1]))
	if err != nil {
		return "", status.Error(codes.Unauthenticated, "invalid access token")
	}
	userID := claims.Subject
	if _, err := uuid.Parse(userID); err != nil {
		return "", status.Error(codes.Unauthenticated, "invalid user identity")
	}
	return userID, nil
}

func toProfileResponse(user *model.User) *authv1.GetProfileResponse {
	return &authv1.GetProfileResponse{
		UserId:    user.ID.String(),
		Email:     user.Email,
		FullName:  user.FullName,
		Status:    user.Status,
		CreatedAt: user.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt: user.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func profileError(err error) error {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, "invalid profile or password input")
	case errors.Is(err, service.ErrInvalidCurrentPassword), errors.Is(err, service.ErrInvalidCredentials):
		return status.Error(codes.Unauthenticated, "current password is incorrect")
	case errors.Is(err, service.ErrPasswordNotSet):
		return status.Error(codes.FailedPrecondition, "password authentication is not enabled for this account")
	case errors.Is(err, service.ErrInactiveAccount):
		return status.Error(codes.PermissionDenied, "account is not active")
	case errors.Is(err, service.ErrUserNotFound):
		return status.Error(codes.NotFound, "user not found")
	default:
		return status.Error(codes.Internal, "account operation failed")
	}
}

// GoogleLogin validates Google's signed ID token before issuing TradeCore tokens.
func (s *AuthGRPCServer) GoogleLogin(ctx context.Context, req *authv1.GoogleLoginRequest) (*authv1.GoogleLoginResponse, error) {
	if strings.TrimSpace(req.GetIdToken()) == "" {
		return nil, status.Error(codes.InvalidArgument, "Google ID token is required")
	}
	user, accessToken, refreshToken, err := s.authService.GoogleLogin(ctx, req.GetIdToken(), s.googleClientID, s.jwtManager)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidGoogleToken):
			return nil, status.Error(codes.Unauthenticated, "invalid Google ID token")
		case errors.Is(err, service.ErrGoogleAccountConflict):
			return nil, status.Error(codes.AlreadyExists, "email already belongs to another account")
		case errors.Is(err, service.ErrInactiveAccount):
			return nil, status.Error(codes.PermissionDenied, "account is not active")
		default:
			return nil, status.Error(codes.Internal, "Google sign-in failed")
		}
	}
	return &authv1.GoogleLoginResponse{UserId: user.ID.String(), Email: user.Email, AccessToken: accessToken, RefreshToken: refreshToken}, nil
}

// Register creates a new user account.
func (s *AuthGRPCServer) Register(
	ctx context.Context,
	req *authv1.RegisterRequest,
) (*authv1.RegisterResponse, error) {
	email := strings.TrimSpace(req.GetEmail())
	password := req.GetPassword()
	fullName := strings.TrimSpace(req.GetFullName())

	if email == "" || password == "" || fullName == "" {
		return nil, status.Error(
			codes.InvalidArgument,
			"email, password and full name are required",
		)
	}

	userID, err := s.authService.Register(
		ctx,
		email,
		password,
		fullName,
	)
	if err != nil {
		if userID != uuid.Nil {
			log.Printf("registration verification email delivery failed: %v", err)
			return &authv1.RegisterResponse{
				UserId:                    userID.String(),
				Email:                     strings.ToLower(strings.TrimSpace(email)),
				EmailVerificationRequired: true,
				VerificationEmailSent:     false,
			}, nil
		}
		switch {
		case errors.Is(err, service.ErrInvalidInput):
			return nil, status.Error(codes.InvalidArgument, err.Error())

		case errors.Is(err, service.ErrEmailExists):
			return nil, status.Error(codes.AlreadyExists, "registration could not be completed")

		default:
			return nil, status.Error(codes.Internal, "registration failed")
		}
	}

	return &authv1.RegisterResponse{
		UserId:                    userID.String(),
		Email:                     strings.ToLower(strings.TrimSpace(email)),
		EmailVerificationRequired: true,
		VerificationEmailSent:     true,
	}, nil
}

func (s *AuthGRPCServer) VerifyEmail(
	ctx context.Context,
	req *authv1.VerifyEmailRequest,
) (*authv1.VerifyEmailResponse, error) {
	userID := strings.TrimSpace(req.GetUserId())
	code := strings.TrimSpace(req.GetOtp())
	if userID == "" || code == "" {
		return nil, status.Error(codes.InvalidArgument, "user_id and otp are required")
	}
	if err := s.authService.VerifyEmail(ctx, userID, code); err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidEmailOTP):
			return nil, status.Error(codes.Unauthenticated, "invalid or expired verification code")
		case errors.Is(err, service.ErrInvalidInput):
			return nil, status.Error(codes.InvalidArgument, "invalid verification request")
		default:
			log.Printf("email verification operation failed: %v", err)
			return nil, status.Error(codes.Unavailable, "email verification is temporarily unavailable")
		}
	}
	return &authv1.VerifyEmailResponse{Success: true}, nil
}

func (s *AuthGRPCServer) ResendEmailOTP(
	ctx context.Context,
	req *authv1.ResendEmailOTPRequest,
) (*authv1.ResendEmailOTPResponse, error) {
	userID := strings.TrimSpace(req.GetUserId())
	if userID == "" {
		return nil, status.Error(codes.InvalidArgument, "user_id is required")
	}
	if err := s.authService.ResendEmailOTP(ctx, userID); err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidInput):
			return nil, status.Error(codes.InvalidArgument, "invalid resend request")
		case errors.Is(err, service.ErrEmailOTPCooldown), errors.Is(err, service.ErrEmailOTPResendRate):
			return nil, status.Error(codes.ResourceExhausted, "verification email resend limit reached")
		default:
			log.Printf("verification email resend failed: %v", err)
			return nil, status.Error(codes.Unavailable, "verification email could not be sent")
		}
	}
	return &authv1.ResendEmailOTPResponse{Accepted: true}, nil
}

// Login authenticates a user and returns access and refresh tokens.
func (s *AuthGRPCServer) Login(
	ctx context.Context,
	req *authv1.LoginRequest,
) (*authv1.LoginResponse, error) {
	email := strings.TrimSpace(req.GetEmail())
	password := req.GetPassword()

	if email == "" || password == "" {
		return nil, status.Error(
			codes.InvalidArgument,
			"email and password are required",
		)
	}

	user, accessToken, refreshToken, err := s.authService.Login(
		ctx,
		email,
		password,
		s.jwtManager,
	)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidInput):
			return nil, status.Error(codes.InvalidArgument, "invalid login input")

		case errors.Is(err, service.ErrInvalidCredentials):
			return nil, status.Error(codes.Unauthenticated, "invalid email or password")

		case errors.Is(err, service.ErrEmailNotVerified):
			return nil, status.Error(codes.FailedPrecondition, "email verification is required")

		case errors.Is(err, service.ErrInactiveAccount):
			return nil, status.Error(codes.PermissionDenied, "account is not active")

		default:
			return nil, status.Error(codes.Internal, "login failed")
		}
	}

	return &authv1.LoginResponse{
		UserId:       user.ID.String(),
		Email:        user.Email,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
	}, nil
}

// RefreshToken validates the old refresh token and issues new tokens.
// RefreshToken validates the old refresh token and issues new tokens.
func (s *AuthGRPCServer) RefreshToken(
	ctx context.Context,
	req *authv1.RefreshTokenRequest,
) (*authv1.RefreshTokenResponse, error) {
	rawToken := strings.TrimSpace(req.GetRefreshToken())

	if rawToken == "" {
		return nil, status.Error(
			codes.InvalidArgument,
			"refresh token is required",
		)
	}

	newRefreshToken, userID, err := s.refreshTokenService.Rotate(
		ctx,
		rawToken,
	)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidRefreshToken),
			errors.Is(err, service.ErrExpiredRefreshToken),
			errors.Is(err, service.ErrRevokedRefreshToken):
			return nil, status.Error(
				codes.Unauthenticated,
				"invalid refresh token",
			)
		default:
			return nil, status.Error(
				codes.Internal,
				"could not refresh session",
			)
		}
	}

	user, err := s.authService.FindUserByID(ctx, userID.String())
	if err != nil {
		return nil, status.Error(
			codes.Unauthenticated,
			"account not found",
		)
	}

	if user.Status != "active" {
		return nil, status.Error(
			codes.PermissionDenied,
			"account is not active",
		)
	}

	newAccessToken, err := s.jwtManager.GenerateAccessToken(
		user.ID.String(),
		user.Email,
	)
	if err != nil {
		return nil, status.Error(
			codes.Internal,
			"could not generate access token",
		)
	}

	return &authv1.RefreshTokenResponse{
		AccessToken:  newAccessToken,
		RefreshToken: newRefreshToken,
	}, nil
}

// Logout revokes a refresh token.
func (s *AuthGRPCServer) Logout(
	ctx context.Context,
	req *authv1.LogoutRequest,
) (*authv1.LogoutResponse, error) {
	rawToken := strings.TrimSpace(req.GetRefreshToken())

	if rawToken == "" {
		return nil, status.Error(
			codes.InvalidArgument,
			"refresh token is required",
		)
	}

	err := s.refreshTokenService.Revoke(ctx, rawToken)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidRefreshToken),
			errors.Is(err, service.ErrExpiredRefreshToken),
			errors.Is(err, service.ErrRevokedRefreshToken):
			return nil, status.Error(
				codes.Unauthenticated,
				"invalid or expired refresh token",
			)

		default:
			return nil, status.Error(
				codes.Internal,
				"could not log out",
			)
		}
	}

	return &authv1.LogoutResponse{
		Success: true,
	}, nil
}

func (s *AuthGRPCServer) GetProfile(
	ctx context.Context,
	_ *authv1.GetProfileRequest,
) (*authv1.GetProfileResponse, error) {
	userID, err := authenticatedUserID(ctx, s.jwtManager)
	if err != nil {
		return nil, err
	}
	user, err := s.authService.GetProfile(ctx, userID)
	if err != nil {
		return nil, profileError(err)
	}
	return toProfileResponse(user), nil
}

func (s *AuthGRPCServer) UpdateProfile(
	ctx context.Context,
	req *authv1.UpdateProfileRequest,
) (*authv1.GetProfileResponse, error) {
	userID, err := authenticatedUserID(ctx, s.jwtManager)
	if err != nil {
		return nil, err
	}
	user, err := s.authService.UpdateProfile(ctx, userID, req.GetFullName())
	if err != nil {
		return nil, profileError(err)
	}
	return toProfileResponse(user), nil
}

func (s *AuthGRPCServer) ChangePassword(
	ctx context.Context,
	req *authv1.ChangePasswordRequest,
) (*authv1.ChangePasswordResponse, error) {
	userID, err := authenticatedUserID(ctx, s.jwtManager)
	if err != nil {
		return nil, err
	}
	if err := s.authService.ChangePassword(ctx, userID, req.GetCurrentPassword(), req.GetNewPassword()); err != nil {
		return nil, profileError(err)
	}
	return &authv1.ChangePasswordResponse{Success: true}, nil
}

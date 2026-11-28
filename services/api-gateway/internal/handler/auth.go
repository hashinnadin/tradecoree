package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/middleware"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/response"
	authv1 "github.com/hashinnadin/TradeCore/services/auth/gen/auth/v1"
	"google.golang.org/grpc/metadata"
)

type AuthHandler struct {
	authClient   authv1.AuthServiceClient
	accessTokens *middleware.AccessTokens
}

func NewAuthHandler(client authv1.AuthServiceClient, accessTokens *middleware.AccessTokens) *AuthHandler {
	return &AuthHandler{
		authClient:   client,
		accessTokens: accessTokens,
	}
}

// -------------------- REGISTER --------------------

type registerRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required,min=10,max=72"`
	FullName string `json:"full_name" binding:"required,min=1,max=100"`
}

func (h *AuthHandler) Register(c *gin.Context) {
	var req registerRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(
			c,
			http.StatusBadRequest,
			"Invalid registration details",
		)
		return
	}

	result, err := h.authClient.Register(
		c.Request.Context(),
		&authv1.RegisterRequest{
			Email:    req.Email,
			Password: req.Password,
			FullName: req.FullName,
		},
	)
	if err != nil {
		response.HandleGRPCError(c, "Register", err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"user_id":                     result.GetUserId(),
		"email":                       result.GetEmail(),
		"email_verification_required": result.GetEmailVerificationRequired(),
		"verification_email_sent":     result.GetVerificationEmailSent(),
	})
}

type verifyEmailRequest struct {
	UserID string `json:"user_id" binding:"required"`
	OTP    string `json:"otp" binding:"required,len=6,numeric"`
}

func (h *AuthHandler) VerifyEmail(c *gin.Context) {
	var req verifyEmailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(c, http.StatusBadRequest, "user_id and a six-digit otp are required")
		return
	}
	result, err := h.authClient.VerifyEmail(c.Request.Context(), &authv1.VerifyEmailRequest{
		UserId: req.UserID,
		Otp:    req.OTP,
	})
	if err != nil {
		response.HandleGRPCError(c, "VerifyEmail", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": result.GetSuccess()})
}

type resendEmailOTPRequest struct {
	UserID string `json:"user_id" binding:"required"`
}

func (h *AuthHandler) ResendEmailOTP(c *gin.Context) {
	var req resendEmailOTPRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(c, http.StatusBadRequest, "user_id is required")
		return
	}
	result, err := h.authClient.ResendEmailOTP(c.Request.Context(), &authv1.ResendEmailOTPRequest{
		UserId: req.UserID,
	})
	if err != nil {
		response.HandleGRPCError(c, "ResendEmailOTP", err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"accepted": result.GetAccepted()})
}

// -------------------- LOGIN --------------------

type loginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

func (h *AuthHandler) Login(c *gin.Context) {
	var req loginRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(
			c,
			http.StatusBadRequest,
			"Email and password are required",
		)
		return
	}

	result, err := h.authClient.Login(
		c.Request.Context(),
		&authv1.LoginRequest{
			Email:    req.Email,
			Password: req.Password,
		},
	)
	if err != nil {
		response.HandleGRPCError(c, "Login", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"user_id":       result.GetUserId(),
		"email":         result.GetEmail(),
		"access_token":  result.GetAccessToken(),
		"refresh_token": result.GetRefreshToken(),
	})
}

// GoogleLogin forwards the opaque ID token; Auth verifies it and never trusts
// profile fields supplied separately by the browser.
type googleLoginRequest struct {
	IDToken string `json:"id_token" binding:"required"`
}

func (h *AuthHandler) GoogleLogin(c *gin.Context) {
	var req googleLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(c, http.StatusBadRequest, "Google ID token is required")
		return
	}
	result, err := h.authClient.GoogleLogin(c.Request.Context(), &authv1.GoogleLoginRequest{IdToken: req.IDToken})
	if err != nil {
		response.HandleGRPCError(c, "GoogleLogin", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"user_id": result.GetUserId(), "email": result.GetEmail(), "access_token": result.GetAccessToken(), "refresh_token": result.GetRefreshToken()})
}

// -------------------- REFRESH TOKEN --------------------

type refreshRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
}

func (h *AuthHandler) RefreshToken(c *gin.Context) {
	var req refreshRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(
			c,
			http.StatusBadRequest,
			"Refresh token is required",
		)
		return
	}

	result, err := h.authClient.RefreshToken(
		c.Request.Context(),
		&authv1.RefreshTokenRequest{
			RefreshToken: req.RefreshToken,
		},
	)
	if err != nil {
		response.HandleGRPCError(c, "RefreshToken", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"access_token":  result.GetAccessToken(),
		"refresh_token": result.GetRefreshToken(),
	})
}

// -------------------- LOGOUT --------------------

type logoutRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
}

func (h *AuthHandler) Logout(c *gin.Context) {
	var req logoutRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(
			c,
			http.StatusBadRequest,
			"Refresh token is required",
		)
		return
	}
	tokenString, err := middleware.BearerToken(c.GetHeader("Authorization"))
	if err != nil {
		response.WriteError(c, http.StatusUnauthorized, "A valid access token is required")
		return
	}
	if err := h.accessTokens.Revoke(c.Request.Context(), tokenString); err != nil {
		if errors.Is(err, middleware.ErrBlacklistUnavailable) {
			response.WriteError(c, http.StatusServiceUnavailable, "Authentication service unavailable")
			return
		}
		response.WriteError(c, http.StatusUnauthorized, "Invalid or expired access token")
		return
	}

	result, err := h.authClient.Logout(
		c.Request.Context(),
		&authv1.LogoutRequest{
			RefreshToken: req.RefreshToken,
		},
	)
	if err != nil {
		response.HandleGRPCError(c, "Logout", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": result.GetSuccess(),
	})
}

func authRPCContext(c *gin.Context) (context.Context, context.CancelFunc, bool) {
	if _, ok := getAuthenticatedUserID(c); !ok {
		return nil, nil, false
	}
	token, err := middleware.BearerToken(c.GetHeader("Authorization"))
	if err != nil {
		response.WriteError(c, http.StatusUnauthorized, "A valid access token is required")
		return nil, nil, false
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	return ctx, cancel, true
}

func profileJSON(profile *authv1.GetProfileResponse) gin.H {
	return gin.H{
		"user_id":    profile.GetUserId(),
		"email":      profile.GetEmail(),
		"full_name":  profile.GetFullName(),
		"status":     profile.GetStatus(),
		"created_at": profile.GetCreatedAt(),
		"updated_at": profile.GetUpdatedAt(),
	}
}

func (h *AuthHandler) GetProfile(c *gin.Context) {
	ctx, cancel, ok := authRPCContext(c)
	if !ok {
		return
	}
	defer cancel()
	profile, err := h.authClient.GetProfile(ctx, &authv1.GetProfileRequest{})
	if err != nil {
		response.HandleGRPCError(c, "GetProfile", err)
		return
	}
	c.JSON(http.StatusOK, profileJSON(profile))
}

type updateProfileRequest struct {
	FullName string `json:"full_name" binding:"required,min=1,max=100"`
}

func (h *AuthHandler) UpdateProfile(c *gin.Context) {
	var req updateProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(c, http.StatusBadRequest, "full_name is required and must be at most 100 characters")
		return
	}
	ctx, cancel, ok := authRPCContext(c)
	if !ok {
		return
	}
	defer cancel()
	profile, err := h.authClient.UpdateProfile(ctx, &authv1.UpdateProfileRequest{FullName: req.FullName})
	if err != nil {
		response.HandleGRPCError(c, "UpdateProfile", err)
		return
	}
	c.JSON(http.StatusOK, profileJSON(profile))
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password" binding:"required"`
	NewPassword     string `json:"new_password" binding:"required,min=10,max=72"`
}

func (h *AuthHandler) ChangePassword(c *gin.Context) {
	var req changePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(c, http.StatusBadRequest, "current_password and a 10-72 character new_password are required")
		return
	}
	ctx, cancel, ok := authRPCContext(c)
	if !ok {
		return
	}
	defer cancel()
	result, err := h.authClient.ChangePassword(ctx, &authv1.ChangePasswordRequest{
		CurrentPassword: req.CurrentPassword,
		NewPassword:     req.NewPassword,
	})
	if err != nil {
		response.HandleGRPCError(c, "ChangePassword", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": result.GetSuccess()})
}

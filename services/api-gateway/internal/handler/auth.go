package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/middleware"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/response"
	authv1 "github.com/hashinnadin/TradeCore/services/auth/gen/auth/v1"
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
		"user_id": result.GetUserId(),
		"email":   result.GetEmail(),
	})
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

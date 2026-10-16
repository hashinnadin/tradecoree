package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
	authv1 "github.com/hashinnadin/TradeCore/services/auth/gen/auth/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type AuthHandler struct {
	authClient authv1.AuthServiceClient
}

func NewAuthHandler(client authv1.AuthServiceClient) *AuthHandler {
	return &AuthHandler{
		authClient: client,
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
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid registration details",
		})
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
		grpcStatus, ok := status.FromError(err)
		if ok && grpcStatus.Code() == codes.AlreadyExists {
			c.JSON(http.StatusConflict, gin.H{
				"error": "Email already registered",
			})
			return
		}

		if ok && grpcStatus.Code() == codes.InvalidArgument {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid registration details",
			})
			return
		}

		c.JSON(http.StatusBadGateway, gin.H{
			"error": "Registration service unavailable or request failed",
		})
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
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Email and password are required",
		})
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
		h.handleAuthError(c, err, "login")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"user_id":       result.GetUserId(),
		"email":         result.GetEmail(),
		"access_token":  result.GetAccessToken(),
		"refresh_token": result.GetRefreshToken(),
	})
}

// -------------------- REFRESH TOKEN --------------------

type refreshRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
}

func (h *AuthHandler) RefreshToken(c *gin.Context) {
	var req refreshRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Refresh token is required",
		})
		return
	}

	result, err := h.authClient.RefreshToken(
		c.Request.Context(),
		&authv1.RefreshTokenRequest{
			RefreshToken: req.RefreshToken,
		},
	)
	if err != nil {
		h.handleAuthError(c, err, "refresh")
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
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Refresh token is required",
		})
		return
	}

	result, err := h.authClient.Logout(
		c.Request.Context(),
		&authv1.LogoutRequest{
			RefreshToken: req.RefreshToken,
		},
	)
	if err != nil {
		h.handleAuthError(c, err, "logout")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": result.GetSuccess(),
	})
}

// -------------------- ERROR HANDLING --------------------

func (h *AuthHandler) handleAuthError(
	c *gin.Context,
	err error,
	operation string,
) {
	grpcStatus, ok := status.FromError(err)

	if !ok {
		c.JSON(http.StatusBadGateway, gin.H{
			"error": "Authentication service unavailable",
		})
		return
	}

	switch grpcStatus.Code() {
	case codes.InvalidArgument:
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid request",
		})

	case codes.Unauthenticated:
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Invalid or expired authentication token",
		})

	case codes.PermissionDenied:
		c.JSON(http.StatusForbidden, gin.H{
			"error": "Operation not permitted",
		})

	default:
		c.JSON(http.StatusBadGateway, gin.H{
			"error": "Authentication service unavailable or request failed",
		})
	}

	_ = operation
}

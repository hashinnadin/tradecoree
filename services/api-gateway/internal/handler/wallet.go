package handler

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/response"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type WalletHandler struct {
	client walletv1.WalletServiceClient
}

func NewWalletHandler(client walletv1.WalletServiceClient) *WalletHandler {
	return &WalletHandler{client: client}
}

// Gets the authenticated user ID from JWT middleware.
func getAuthenticatedUserID(c *gin.Context) (string, bool) {
	value, exists := c.Get("user_id")
	if !exists {
		response.WriteError(c, http.StatusUnauthorized, "authentication required")
		return "", false
	}

	userID, ok := value.(string)
	if !ok || userID == "" {
		response.WriteError(c, http.StatusUnauthorized, "invalid authenticated user")
		return "", false
	}

	return userID, true
}

// Adds user ID metadata and a timeout to the outgoing gRPC request.
func walletContext(c *gin.Context, userID string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", userID)
	return ctx, cancel
}

// GET /api/v1/wallet/balance
func (h *WalletHandler) GetWalletBalance(c *gin.Context) {
	userID, ok := getAuthenticatedUserID(c)
	if !ok {
		return
	}

	ctx, cancel := walletContext(c, userID)
	defer cancel()

	result, err := h.client.GetBalance(
		ctx,
		&walletv1.GetBalanceRequest{},
		grpc.WaitForReady(true),
	)
	if err != nil {
		response.HandleGRPCError(c, "GetWalletBalance", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"wallet_id":         result.GetWalletId(),
		"currency":          result.GetCurrency(),
		"available_balance": result.GetAvailableBalance(),
		"reserved_balance":  result.GetReservedBalance(),
	})
}

// POST /api/v1/wallet/deposit
// For paper-trading virtual funds only.
func (h *WalletHandler) AddFunds(c *gin.Context) {
	userID, ok := getAuthenticatedUserID(c)
	if !ok {
		return
	}

	var req struct {
		Amount         string `json:"amount" binding:"required"`
		IdempotencyKey string `json:"idempotency_key" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(
			c,
			http.StatusBadRequest,
			"amount and idempotency_key are required",
		)
		return
	}

	ctx, cancel := walletContext(c, userID)
	defer cancel()

	result, err := h.client.AddFunds(
		ctx,
		&walletv1.AddFundsRequest{
			Amount:         req.Amount,
			IdempotencyKey: req.IdempotencyKey,
		},
		grpc.WaitForReady(true),
	)
	if err != nil {
		response.HandleGRPCError(c, "AddFunds", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"transaction_id":    result.GetTransactionId(),
		"available_balance": result.GetAvailableBalance(),
		"reserved_balance":  result.GetReservedBalance(),
	})
}

// POST /api/v1/wallet/withdraw
func (h *WalletHandler) WithdrawFunds(c *gin.Context) {
	userID, ok := getAuthenticatedUserID(c)
	if !ok {
		return
	}

	var req struct {
		Amount         string `json:"amount" binding:"required"`
		IdempotencyKey string `json:"idempotency_key" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(
			c,
			http.StatusBadRequest,
			"amount and idempotency_key are required",
		)
		return
	}

	ctx, cancel := walletContext(c, userID)
	defer cancel()

	result, err := h.client.WithdrawFunds(
		ctx,
		&walletv1.WithdrawFundsRequest{
			Amount:         req.Amount,
			IdempotencyKey: req.IdempotencyKey,
		},
		grpc.WaitForReady(true),
	)
	if err != nil {
		response.HandleGRPCError(c, "WithdrawFunds", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"transaction_id":    result.GetTransactionId(),
		"available_balance": result.GetAvailableBalance(),
		"reserved_balance":  result.GetReservedBalance(),
	})
}

// GET /api/v1/wallet/transactions?limit=20&offset=0
func (h *WalletHandler) GetTransactionHistory(c *gin.Context) {
	userID, ok := getAuthenticatedUserID(c)
	if !ok {
		return
	}

	limit := int32(20)
	offset := int32(0)

	if rawLimit := c.Query("limit"); rawLimit != "" {
		value, err := strconv.ParseInt(rawLimit, 10, 32)
		if err != nil || value <= 0 || value > 100 {
			response.WriteError(
				c,
				http.StatusBadRequest,
				"limit must be between 1 and 100",
			)
			return
		}
		limit = int32(value)
	}

	if rawOffset := c.Query("offset"); rawOffset != "" {
		value, err := strconv.ParseInt(rawOffset, 10, 32)
		if err != nil || value < 0 {
			response.WriteError(
				c,
				http.StatusBadRequest,
				"offset must be zero or greater",
			)
			return
		}
		offset = int32(value)
	}

	ctx, cancel := walletContext(c, userID)
	defer cancel()

	result, err := h.client.GetTransactionHistory(
		ctx,
		&walletv1.GetTransactionHistoryRequest{
			Limit:  limit,
			Offset: offset,
		},
		grpc.WaitForReady(true),
	)
	if err != nil {
		response.HandleGRPCError(c, "GetTransactionHistory", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"transactions": result.GetTransactions(),
		"limit":        limit,
		"offset":       offset,
	})
}

// POST /api/v1/wallet/reserve
func (h *WalletHandler) ReserveFunds(c *gin.Context) {
	userID, ok := getAuthenticatedUserID(c)
	if !ok {
		return
	}

	var req struct {
		OrderID        string `json:"order_id" binding:"required"`
		Amount         string `json:"amount" binding:"required"`
		IdempotencyKey string `json:"idempotency_key" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(
			c,
			http.StatusBadRequest,
			"order_id, amount and idempotency_key are required",
		)
		return
	}

	ctx, cancel := walletContext(c, userID)
	defer cancel()

	result, err := h.client.ReserveFunds(
		ctx,
		&walletv1.ReserveFundsRequest{
			OrderId:        req.OrderID,
			Amount:         req.Amount,
			IdempotencyKey: req.IdempotencyKey,
		},
		grpc.WaitForReady(true),
	)
	if err != nil {
		response.HandleGRPCError(c, "ReserveFunds", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"available_balance": result.GetAvailableBalance(),
		"reserved_balance":  result.GetReservedBalance(),
	})
}

// POST /api/v1/wallet/release
func (h *WalletHandler) ReleaseFunds(c *gin.Context) {
	userID, ok := getAuthenticatedUserID(c)
	if !ok {
		return
	}

	var req struct {
		OrderID        string `json:"order_id" binding:"required"`
		Amount         string `json:"amount" binding:"required"`
		IdempotencyKey string `json:"idempotency_key" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		response.WriteError(
			c,
			http.StatusBadRequest,
			"order_id, amount and idempotency_key are required",
		)
		return
	}

	ctx, cancel := walletContext(c, userID)
	defer cancel()

	result, err := h.client.ReleaseFunds(
		ctx,
		&walletv1.ReleaseFundsRequest{
			OrderId:        req.OrderID,
			Amount:         req.Amount,
			IdempotencyKey: req.IdempotencyKey,
		},
		grpc.WaitForReady(true),
	)
	if err != nil {
		response.HandleGRPCError(c, "ReleaseFunds", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"available_balance": result.GetAvailableBalance(),
		"reserved_balance":  result.GetReservedBalance(),
	})
}

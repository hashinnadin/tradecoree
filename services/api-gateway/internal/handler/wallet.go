package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type WalletHandler struct {
	client walletv1.WalletServiceClient
}

func NewWalletHandler(client walletv1.WalletServiceClient) *WalletHandler {
	return &WalletHandler{
		client: client,
	}
}

func (h *WalletHandler) GetWalletBalance(c *gin.Context) {
	userIDValue, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "authentication required",
		})
		return
	}

	userID, ok := userIDValue.(string)
	if !ok || userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "invalid authenticated user",
		})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", userID)

	response, err := h.client.GetBalance(ctx, &walletv1.GetBalanceRequest{}, grpc.WaitForReady(true))
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"error": "wallet service request failed",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"wallet_id":         response.GetWalletId(),
		"currency":          response.GetCurrency(),
		"available_balance": response.GetAvailableBalance(),
		"reserved_balance":  response.GetReservedBalance(),
	})
}

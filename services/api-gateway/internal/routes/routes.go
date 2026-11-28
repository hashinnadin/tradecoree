package routes

import (
	"github.com/gin-gonic/gin"
	authhandler "github.com/hashinnadin/TradeCore/services/api-gateway/internal/handler"
)

// SetupRoutes registers the API Gateway's public and protected routes.
func SetupRoutes(r *gin.Engine, authHandler *authhandler.AuthHandler, walletHandler *authhandler.WalletHandler, tradingHandler *authhandler.TradingHandler, jwtMiddleware gin.HandlerFunc) {
	// Public health check.
	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"service": "api-gateway",
			"status":  "ok",
		})
	})

	// Public authentication routes.
	r.POST("/api/v1/auth/register", authHandler.Register)
	r.POST("/api/v1/auth/verify-email", authHandler.VerifyEmail)
	r.POST("/api/v1/auth/resend-email-otp", authHandler.ResendEmailOTP)
	r.POST("/api/v1/auth/login", authHandler.Login)
	r.POST("/api/v1/auth/google", authHandler.GoogleLogin)
	r.POST("/api/v1/auth/refresh", authHandler.RefreshToken)
	r.POST("/api/v1/auth/logout", authHandler.Logout)

	// Protected routes.
	protected := r.Group("/api/v1")
	protected.Use(jwtMiddleware)
	protected.GET("/auth/profile", authHandler.GetProfile)
	protected.PUT("/auth/profile", authHandler.UpdateProfile)
	protected.POST("/auth/change-password", authHandler.ChangePassword)

	protected.GET("/protected", func(c *gin.Context) {
		userID, _ := c.Get("user_id")

		c.JSON(200, gin.H{
			"message": "Authenticated successfully",
			"user_id": userID,
		})
	})
	protected.GET("/wallet/balance", walletHandler.GetWalletBalance)
	protected.POST("/wallet/deposit", walletHandler.AddFunds)
	protected.POST("/wallet/withdraw", walletHandler.WithdrawFunds)
	protected.GET("/wallet/transactions", walletHandler.GetTransactionHistory)
	protected.POST("/wallet/reserve", walletHandler.ReserveFunds)
	protected.POST("/wallet/release", walletHandler.ReleaseFunds)

	// Order routes are protected by the same JWT middleware as wallet routes.
	orders := r.Group("/api/orders")
	orders.Use(jwtMiddleware)
	orders.POST("", tradingHandler.CreateOrder)
	orders.GET("/:id", tradingHandler.GetOrder)
	orders.GET("", tradingHandler.GetOrderHistory)
	orders.PATCH("/:id", tradingHandler.ModifyOrder)
	orders.DELETE("/:id", tradingHandler.CancelOrder)
}

package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/client"
	authhandler "github.com/hashinnadin/TradeCore/services/api-gateway/internal/handler"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/middleware"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/routes"
	"github.com/joho/godotenv"
	"github.com/redis/go-redis/v9"
)

func main() {
	if err := godotenv.Load(".env.api-gateway"); err != nil {
		log.Println(".env.api-gateway file not found; using environment variables")
	}

	// Connect to Auth Service.
	authClient, conn, err := client.NewAuthClient()
	if err != nil {
		log.Fatalf("Failed to connect to Auth Service: %v", err)
	}
	defer conn.Close()

	// Connect to Wallet Service.
	walletClient, walletConn, err := client.NewWalletClient()
	if err != nil {
		log.Fatalf("Failed to connect to Wallet Service: %v", err)
	}
	defer walletConn.Close()

	// Use one Redis connection for both logout and protected-route checks.
	redisAddr := os.Getenv("REDIS_ADDR")
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}
	redisClient := redis.NewClient(&redis.Options{Addr: redisAddr, Password: os.Getenv("REDIS_PASSWORD")})
	defer redisClient.Close()
	redisCtx, redisCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer redisCancel()
	if err := redisClient.Ping(redisCtx).Err(); err != nil {
		log.Fatalf("Redis connection failed: %v", err)
	}
	blacklist := middleware.NewRedisBlacklist(redisClient)

	// Load JWT public key and initialize shared token validation.
	publicKeyPath := os.Getenv("JWT_PUBLIC_KEY_PATH")
	if publicKeyPath == "" {
		log.Fatal("JWT_PUBLIC_KEY_PATH is required")
	}

	accessTokens, err := middleware.NewAccessTokens(publicKeyPath, blacklist)
	if err != nil {
		log.Fatalf("Failed to initialize access token validation: %v", err)
	}
	jwtMiddleware := middleware.JWTAuthMiddleware(accessTokens)

	// Initialize handlers.
	authHandler := authhandler.NewAuthHandler(authClient, accessTokens)

	walletHandler := authhandler.NewWalletHandler(walletClient)

	// Initialize Gin router.
	r := gin.Default()

	routes.SetupRoutes(r, authHandler, walletHandler, jwtMiddleware)

	log.Println("API Gateway running on :8080")

	if err := r.Run(":8080"); err != nil {
		log.Fatalf("API Gateway failed: %v", err)
	}
}

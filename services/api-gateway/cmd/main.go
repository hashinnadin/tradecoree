package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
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

	// Connect once to Trading Service and reuse the gRPC connection for orders.
	tradingClient, tradingConn, tradingConfig, err := client.NewTradingClient()
	if err != nil {
		log.Fatalf("Failed to connect to Trading Service: %v", err)
	}
	defer tradingConn.Close()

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
	tradingHandler := authhandler.NewTradingHandler(tradingClient, tradingConfig.RPCTimeout)

	// Initialize Gin router.
	r := gin.Default()

	routes.SetupRoutes(r, authHandler, walletHandler, tradingHandler, jwtMiddleware)

	server := &http.Server{Addr: ":8080", Handler: r}
	serveErr := make(chan error, 1)
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()
	log.Println("API Gateway running on :8080")

	shutdownContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case <-shutdownContext.Done():
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.Printf("API Gateway graceful shutdown failed: %v", err)
			_ = server.Close()
		}
	case err := <-serveErr:
		log.Printf("API Gateway failed: %v", err)
		_ = server.Close()
	}
	// Deferred close calls now run for the shared Auth, Wallet, and Trading
	// gRPC connections after HTTP requests have drained.
}

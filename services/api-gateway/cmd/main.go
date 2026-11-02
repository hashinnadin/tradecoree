package main

import (
	"log"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/client"
	authhandler "github.com/hashinnadin/TradeCore/services/api-gateway/internal/handler"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/middleware"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/routes"
	"github.com/joho/godotenv"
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

	// Load JWT public key and initialize middleware.
	publicKeyPath := os.Getenv("JWT_PUBLIC_KEY_PATH")
	if publicKeyPath == "" {
		log.Fatal("JWT_PUBLIC_KEY_PATH is required")
	}

	jwtMiddleware, err := middleware.JWTAuthMiddleware(publicKeyPath)
	if err != nil {
		log.Fatalf("Failed to initialize JWT middleware: %v", err)
	}

	// Initialize handlers.
	authHandler := authhandler.NewAuthHandler(authClient)

	walletHandler := authhandler.NewWalletHandler(walletClient)

	// Initialize Gin router.
	r := gin.Default()

	routes.SetupRoutes(r, authHandler, walletHandler, jwtMiddleware)

	log.Println("API Gateway running on :8080")

	if err := r.Run(":8080"); err != nil {
		log.Fatalf("API Gateway failed: %v", err)
	}
}

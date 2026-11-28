package main

import (
	"context"
	"log"
	"net"
	"os"
	"time"

	authv1 "github.com/hashinnadin/TradeCore/services/auth/gen/auth/v1"
	"github.com/hashinnadin/TradeCore/services/auth/internal/config"
	"github.com/hashinnadin/TradeCore/services/auth/internal/handler"
	"github.com/hashinnadin/TradeCore/services/auth/internal/model"
	"github.com/hashinnadin/TradeCore/services/auth/internal/repository"
	"github.com/hashinnadin/TradeCore/services/auth/internal/service"
	"github.com/joho/godotenv"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
)

func main() {
	// Load environment variables
	if err := godotenv.Load(".env.auth"); err != nil {
		log.Println(".env.auth file not found; using environment variables")
	}

	// Load JWT configuration
	jwtConfig, err := config.LoadJWTConfig()
	if err != nil {
		log.Fatalf("JWT configuration failed: %v", err)
	}
	googleClientID := config.Load().GoogleClientID
	if googleClientID == "" {
		log.Fatal("GOOGLE_CLIENT_ID is required")
	}
	emailOTPConfig, err := config.LoadEmailOTPConfig()
	if err != nil {
		log.Fatalf("Email verification configuration failed: %v", err)
	}

	// Connect to PostgreSQL
	dsn := "host=" + os.Getenv("AUTH_DB_HOST") +
		" port=" + os.Getenv("AUTH_DB_PORT") +
		" user=" + os.Getenv("AUTH_DB_USER") +
		" password=" + os.Getenv("AUTH_DB_PASSWORD") +
		" dbname=" + os.Getenv("AUTH_DB_NAME") +
		" sslmode=disable"

	db, err := repository.ConnectDB(dsn)
	if err != nil {
		log.Fatalf("Database connection failed: %v", err)
	}

	log.Println("Auth database connected successfully")

	// Run database migration
	if err := db.AutoMigrate(
		&model.User{},
		&model.GoogleIdentity{},
		&model.RefreshToken{},
	); err != nil {
		log.Fatalf("Database migration failed: %v", err)
	}

	log.Println("Auth database migration completed")

	redisClient := redis.NewClient(&redis.Options{
		Addr:     emailOTPConfig.RedisAddr,
		Password: emailOTPConfig.RedisPassword,
	})
	defer redisClient.Close()
	redisCtx, redisCancel := context.WithTimeout(context.Background(), 3*time.Second)
	if err := redisClient.Ping(redisCtx).Err(); err != nil {
		redisCancel()
		log.Fatalf("Auth Redis connection failed: %v", err)
	}
	redisCancel()

	emailSender, err := service.NewSMTPEmailSender(service.SMTPEmailConfig{
		Host:     emailOTPConfig.SMTPHost,
		Port:     emailOTPConfig.SMTPPort,
		Username: emailOTPConfig.SMTPUsername,
		Password: emailOTPConfig.SMTPPassword,
		From:     emailOTPConfig.SMTPFrom,
		Timeout:  emailOTPConfig.SMTPTimeout,
	})
	if err != nil {
		log.Fatalf("Email sender initialization failed: %v", err)
	}
	emailOTPService, err := service.NewEmailOTPService(
		repository.NewRedisOTPStore(redisClient),
		emailSender,
		service.EmailOTPOptions{
			HMACKey:        emailOTPConfig.HMACKey,
			TTL:            emailOTPConfig.TTL,
			ResendCooldown: emailOTPConfig.ResendCooldown,
			ResendWindow:   emailOTPConfig.ResendWindow,
			MaxAttempts:    emailOTPConfig.MaxAttempts,
			MaxResends:     emailOTPConfig.MaxResends,
		},
	)
	if err != nil {
		log.Fatalf("Email verification initialization failed: %v", err)
	}

	// Initialize JWT Manager
	jwtManager, err := service.NewJWTManager(
		jwtConfig.PrivateKeyPath,
		jwtConfig.PublicKeyPath,
		jwtConfig.AccessTokenExpiry,
	)
	if err != nil {
		log.Fatalf("JWT manager initialization failed: %v", err)
	}

	log.Println("JWT manager initialized successfully")

	// Create gRPC listener
	listener, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatalf("Failed to listen on port 50051: %v", err)
	}

	// Create gRPC server
	grpcServer := grpc.NewServer()

	// Initialize Auth gRPC handler
	// JWT Manager will be connected in the next step.

	userRepository := repository.NewUserRepository(db)
	refreshTokenRepository := repository.NewRefreshTokenRepository(db)
	refreshTokenService := service.NewRefreshTokenService(refreshTokenRepository)
	authService := service.NewAuthService(userRepository, refreshTokenService, emailOTPService)
	authServer := handler.NewAuthGRPCServer(authService, refreshTokenService, jwtManager, googleClientID)
	authv1.RegisterAuthServiceServer(grpcServer, authServer)

	log.Println("Auth Service listening on :50051")

	// Start server
	if err := grpcServer.Serve(listener); err != nil {
		log.Fatalf("gRPC server failed: %v", err)
	}
}

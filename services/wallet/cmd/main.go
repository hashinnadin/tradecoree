package main

import (
	"log"
	"net"
	"os"

	"github.com/hashinnadin/TradeCore/services/wallet/application/usecase"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/adapter"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/config"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/handler"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/repository"
	"github.com/hashinnadin/TradeCore/services/wallet/internal/service"
	"github.com/hashinnadin/TradeCore/services/wallet/migrations"
	"github.com/joho/godotenv"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func main() {
	if err := godotenv.Load(".env.wallet"); err != nil {
		log.Println(".env.wallet file not found; checking system environment variables.")
	}

	log.Println("Starting TradeCore Wallet Service...")

	db, err := config.ConnectDatabase()
	if err != nil {
		log.Fatalf("Wallet database connection failed: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		log.Fatalf("Failed to get database connection: %v", err)
	}
	defer sqlDB.Close()

	log.Println("Wallet database connected successfully.")
	if err := migrations.Apply(db); err != nil {
		log.Fatalf("Wallet database migration failed: %v", err)
	}
	log.Println("Wallet database migration completed.")

	walletRepo := repository.NewWalletRepository(db)
	transactionRepo := repository.NewTransactionRepository(db)

	walletService := service.NewWalletService(
		db,
		walletRepo,
		transactionRepo,
	)

	walletRepository := adapter.NewWalletServiceAdapter(walletService)
	walletUseCase := usecase.NewWalletUseCase(walletRepository)
	walletHandler := handler.NewWalletHandler(walletUseCase)

	port := os.Getenv("WALLET_GRPC_PORT")
	if port == "" {
		port = "50052"
	}

	tlsConfig, err := config.LoadGRPCServerTLS()
	if err != nil {
		log.Fatalf("Wallet gRPC TLS configuration failed: %v", err)
	}
	gatewayDNSName, tradingDNSName, err := config.LoadGRPCClientIdentities()
	if err != nil {
		log.Fatalf("Wallet gRPC client authorization configuration failed: %v", err)
	}

	listener, err := net.Listen("tcp", ":"+port)
	if err != nil {
		log.Fatalf("Failed to listen on port %s: %v", port, err)
	}

	grpcServer := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(tlsConfig)),
		grpc.UnaryInterceptor(handler.InternalCallerAuthorizationUnaryInterceptor(gatewayDNSName, tradingDNSName)),
	)

	walletv1.RegisterWalletServiceServer(grpcServer, walletHandler)

	log.Printf("Wallet gRPC server listening on port %s", port)

	if err := grpcServer.Serve(listener); err != nil {
		log.Fatalf("Wallet gRPC server failed: %v", err)
	}
}

package main

import (
	"context"
	"errors"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/grpcclient"
	"github.com/hashinnadin/TradeCore/services/trading/application/usecase"
	applicationworker "github.com/hashinnadin/TradeCore/services/trading/application/worker"
	tradingv1 "github.com/hashinnadin/TradeCore/services/trading/gen/trading/v1"

	repository "github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/internal/config"
	"github.com/hashinnadin/TradeCore/services/trading/internal/handler"
	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
	"github.com/hashinnadin/TradeCore/services/trading/migrations"
	"github.com/joho/godotenv"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func main() {
	if err := godotenv.Load(".env.trading"); err != nil {
		log.Println(".env.trading file not found; using environment variables")
	}
	startupConfig, err := loadTradingStartupConfig()
	if err != nil {
		log.Fatalf("Trading startup configuration failed: %v", err)
	}
	log.Printf("Trading matching worker configuration loaded: max_partitions=%d ownership_lease=%s renewal_interval=%s command_lease=%s poll_interval=%s shutdown_timeout=%s",
		startupConfig.MatchingWorker.MaxPartitions,
		startupConfig.MatchingWorker.OwnershipLease,
		startupConfig.MatchingWorker.RenewalInterval,
		startupConfig.MatchingWorker.CommandLease,
		startupConfig.MatchingWorker.PollInterval,
		startupConfig.MatchingWorker.ShutdownTimeout,
	)
	grpcTLSConfig, gatewayDNSName, err := config.LoadGRPCServerTLS()
	if err != nil {
		log.Fatalf("Trading gRPC TLS configuration failed: %v", err)
	}
	walletConfig, err := config.LoadWalletGRPCConfig()
	if err != nil {
		log.Fatalf("Trading Wallet gRPC client configuration failed: %v", err)
	}
	portfolioConfig, err := config.LoadPortfolioGRPCConfig()
	if err != nil {
		log.Fatalf("Trading Portfolio gRPC client configuration failed: %v", err)
	}

	log.Println("Starting TradeCore Trading Service...")
	db, err := config.ConnectDatabase()
	if err != nil {
		log.Fatalf("Trading database connection failed: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		log.Fatalf("Failed to get Trading SQL connection: %v", err)
	}
	defer sqlDB.Close()
	if err := migrations.Apply(db); err != nil {
		log.Fatalf("Trading database migration failed: %v", err)
	}

	interval := 30 * time.Second
	if configured := os.Getenv("TRADING_ORDER_EXPIRY_INTERVAL_SECONDS"); configured != "" {
		seconds, parseErr := strconv.Atoi(configured)
		if parseErr != nil || seconds <= 0 {
			log.Fatalf("TRADING_ORDER_EXPIRY_INTERVAL_SECONDS must be a positive integer")
		}
		interval = time.Duration(seconds) * time.Second
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	orderRepo := repository.NewOrderRepository(db)
	walletOperationRepo := repository.NewWalletOperationRepository(db)
	portfolioOperationRepo := repository.NewPortfolioOperationRepository(db)
	orderStore := repository.NewOrderPortAdapter(orderRepo)
	recoveryService := usecase.NewRecoveryUseCase(repository.NewRecoveryStoreAdapter(orderRepo), usecase.DefaultRecoveryBatchSize)
	orderService := usecase.NewOrderUseCase(orderStore)
	worker := service.NewOrderExpiryWorker(orderService, interval, 100)
	walletConn, walletClient, err := service.DialWalletGRPC(walletConfig)
	if err != nil {
		log.Fatalf("Trading Wallet gRPC client initialization failed: %v", err)
	}
	defer walletConn.Close()
	walletWorker := applicationworker.NewWalletOperationWorker(
		repository.NewWalletOperationStoreAdapter(walletOperationRepo),
		grpcclient.NewWalletClient(walletClient), walletConfig.Timeout, walletConfig.Lease,
	)
	portfolioConn, portfolioClient, err := service.DialPortfolioGRPC(portfolioConfig)
	if err != nil {
		log.Fatalf("Trading Portfolio gRPC client initialization failed: %v", err)
	}
	defer portfolioConn.Close()
	portfolioWorker := applicationworker.NewPortfolioOperationWorker(
		repository.NewPortfolioOperationStoreAdapter(portfolioOperationRepo),
		grpcclient.NewPortfolioClient(portfolioClient), portfolioConfig.Timeout, portfolioConfig.Lease,
	)
	port := os.Getenv("TRADING_GRPC_PORT")
	if port == "" {
		port = "50053"
	}
	listener, err := net.Listen("tcp", ":"+port)
	if err != nil {
		log.Fatalf("Trading gRPC listener failed on port %s: %v", port, err)
	}
	if _, err := runRecoveryBeforeAllWorkers(ctx, recoveryService, worker, walletWorker, portfolioWorker, logRecoverySummary); err != nil {
		_ = listener.Close()
		log.Fatalf("Trading startup recovery/worker initialization failed: %v", err)
	}
	grpcServer := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(grpcTLSConfig)),
		grpc.UnaryInterceptor(handler.GatewayAuthorizationUnaryInterceptor(gatewayDNSName)),
	)
	tradingv1.RegisterTradingServiceServer(grpcServer, handler.NewTradingGRPCServer(orderService))
	serveErr := make(chan error, 1)
	go func() { serveErr <- grpcServer.Serve(listener) }()
	log.Printf("Trading gRPC server listening on port %s", port)
	log.Printf("Trading order expiry worker started with interval %s", interval)
	log.Println("Trading Wallet reservation worker started")
	log.Println("Trading Portfolio share reservation worker started")

	select {
	case <-ctx.Done():
		stopped := make(chan struct{})
		go func() {
			grpcServer.GracefulStop()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-time.After(10 * time.Second):
			grpcServer.Stop()
			<-stopped
		}
	case err := <-serveErr:
		if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			log.Printf("Trading gRPC server stopped with error: %v", err)
		}
		stop()
	}
	log.Println("Trading Service shutting down")
}

func logRecoverySummary(summary usecase.RecoverySummary) {
	level := "INFO"
	if summary.ScanErrors > 0 {
		level = "ERROR"
	} else if summary.InconsistentOrders > 0 {
		level = "WARN"
	}
	log.Printf(
		"%s Trading order recovery: scanned=%d consistent=%d inconsistent=%d status_counts=%v inconsistency_counts=%v duration=%s scan_errors=%d",
		level,
		summary.ScannedOrders,
		summary.ConsistentOrders,
		summary.InconsistentOrders,
		summary.CountsByStatus,
		summary.CountsByInconsistency,
		summary.Duration,
		summary.ScanErrors,
	)
}

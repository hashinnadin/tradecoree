package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hashinnadin/TradeCore/services/portfolio/adapters/inbound/grpc"
	repository "github.com/hashinnadin/TradeCore/services/portfolio/adapters/outbound/postgres"
	"github.com/hashinnadin/TradeCore/services/portfolio/application/usecase"
	portfoliov1 "github.com/hashinnadin/TradeCore/services/portfolio/gen/portfolio/v1"
	"github.com/hashinnadin/TradeCore/services/portfolio/infrastructure/config"
	"github.com/hashinnadin/TradeCore/services/portfolio/infrastructure/postgres/migrations"
	"github.com/joho/godotenv"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := godotenv.Load(".env.portfolio"); err != nil {
		slog.Info("Portfolio env file not found; using process environment")
	}

	tlsConfig, tradingDNSName, err := config.LoadGRPCServerTLS()
	if err != nil {
		slog.Error("Portfolio gRPC TLS configuration failed", "error", err)
		os.Exit(1)
	}
	db, err := config.ConnectDatabase()
	if err != nil {
		slog.Error("Portfolio database connection failed", "error", err)
		os.Exit(1)
	}
	sqlDB, err := db.DB()
	if err != nil {
		slog.Error("failed to get Portfolio SQL connection", "error", err)
		os.Exit(1)
	}
	defer sqlDB.Close()
	if err := migrations.Apply(db); err != nil {
		slog.Error("Portfolio database migration failed", "error", err)
		os.Exit(1)
	}
	portfolioRepository := repository.NewPortfolioRepository(db)
	portfolioService := usecase.NewPortfolioUseCase(portfolioRepository)

	port := os.Getenv("PORTFOLIO_GRPC_PORT")
	if port == "" {
		port = "50054"
	}
	listener, err := net.Listen("tcp", ":"+port)
	if err != nil {
		slog.Error("Portfolio gRPC listener failed", "port", port, "error", err)
		os.Exit(1)
	}

	grpcServer, healthServer := handler.NewGRPCServer(
		tradingDNSName,
		grpc.Creds(credentials.NewTLS(tlsConfig)),
	)
	portfoliov1.RegisterPortfolioServiceServer(grpcServer, handler.NewPortfolioGRPCServer(portfolioService))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	serveErr := make(chan error, 1)
	go func() { serveErr <- grpcServer.Serve(listener) }()
	slog.Info("Portfolio gRPC server started", "port", port)

	select {
	case <-ctx.Done():
		healthServer.Shutdown()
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
		slog.Info("Portfolio gRPC server stopped")
	case err := <-serveErr:
		if err != nil && !errors.Is(err, grpc.ErrServerStopped) && !errors.Is(err, net.ErrClosed) {
			slog.Error("Portfolio gRPC server failed", "error", err)
			os.Exit(1)
		}
	}
}

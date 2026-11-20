package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/internal/config"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
	"github.com/hashinnadin/TradeCore/services/trading/migrations"
	"github.com/joho/godotenv"
)

func main() {
	if err := godotenv.Load(".env.trading"); err != nil {
		log.Println(".env.trading file not found; using environment variables")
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
	recoveryService := service.NewRecoveryService(orderRepo, service.DefaultRecoveryBatchSize)
	orderService := service.NewOrderService(orderRepo)
	worker := service.NewOrderExpiryWorker(orderService, interval, 100)
	if _, err := runRecoveryBeforeExpiry(ctx, recoveryService, worker, logRecoverySummary); err != nil {
		log.Fatalf("Trading startup recovery failed; expiry worker was not started: %v", err)
	}
	log.Printf("Trading order expiry worker started with interval %s", interval)
	<-ctx.Done()
	log.Println("Trading Service shutting down")
}

func logRecoverySummary(summary service.RecoverySummary) {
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

package postgres

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	model "github.com/hashinnadin/TradeCore/services/portfolio/domain"
	"github.com/hashinnadin/TradeCore/services/portfolio/infrastructure/postgres/migrations"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPortfolioShareReservationsPostgres(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("PORTFOLIO_TEST_DB_DSN"))
	if dsn == "" {
		t.Skip("set PORTFOLIO_TEST_DB_DSN to a disposable PostgreSQL database")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping test database: %v", err)
	}
	if err := migrations.Apply(db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	repo := NewPortfolioRepository(db)
	ctx := context.Background()

	t.Run("reservation release and idempotency", func(t *testing.T) {
		userID, symbol := seedHolding(t, db, 10)
		orderID := uuid.New()
		reserveKey := uuid.NewString()
		first, err := repo.ReserveShares(ctx, userID, orderID, symbol, 4, reserveKey)
		if err != nil || first.RemainingQuantity != 4 {
			t.Fatalf("reserve result=%+v err=%v", first, err)
		}
		retry, err := repo.ReserveShares(ctx, userID, orderID, symbol, 4, reserveKey)
		if err != nil || retry.RemainingQuantity != 4 {
			t.Fatalf("duplicate reserve result=%+v err=%v", retry, err)
		}
		if _, err := repo.ReserveShares(ctx, userID, uuid.New(), symbol, 3, reserveKey); !errors.Is(err, model.ErrIdempotencyConflict) {
			t.Fatalf("conflicting reserve key error=%v", err)
		}

		releaseKey := uuid.NewString()
		released, err := repo.ReleaseShares(ctx, userID, orderID, releaseKey)
		if err != nil || released.RemainingQuantity != 0 || released.ReleasedQuantity != 4 {
			t.Fatalf("release result=%+v err=%v", released, err)
		}
		retryRelease, err := repo.ReleaseShares(ctx, userID, orderID, releaseKey)
		if err != nil || retryRelease.ReleasedQuantity != 4 {
			t.Fatalf("duplicate release result=%+v err=%v", retryRelease, err)
		}
		alreadyReleased, err := repo.ReleaseShares(ctx, userID, orderID, uuid.NewString())
		if err != nil || alreadyReleased.ReleasedQuantity != 4 {
			t.Fatalf("repeated release result=%+v err=%v", alreadyReleased, err)
		}
		holding, err := repo.GetHolding(ctx, userID, symbol)
		if err != nil || holding.ReservedQuantity != 0 {
			t.Fatalf("holding after release=%+v err=%v", holding, err)
		}
		if _, err := repo.ReleaseShares(ctx, uuid.New(), orderID, uuid.NewString()); !errors.Is(err, model.ErrReservationNotFound) {
			t.Fatalf("other user's release error=%v", err)
		}
		if _, err := repo.GetHolding(ctx, uuid.New(), symbol); !errors.Is(err, model.ErrHoldingNotFound) {
			t.Fatalf("other user's holding lookup error=%v", err)
		}
	})

	t.Run("insufficient holdings", func(t *testing.T) {
		userID, symbol := seedHolding(t, db, 2)
		_, err := repo.ReserveShares(ctx, userID, uuid.New(), symbol, 3, uuid.NewString())
		if !errors.Is(err, model.ErrInsufficientShares) {
			t.Fatalf("reserve error=%v, want insufficient shares", err)
		}
	})

	t.Run("concurrent reservations do not oversell", func(t *testing.T) {
		userID, symbol := seedHolding(t, db, 10)
		var wg sync.WaitGroup
		results := make(chan error, 2)
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := repo.ReserveShares(ctx, userID, uuid.New(), symbol, 7, uuid.NewString())
				results <- err
			}()
		}
		wg.Wait()
		close(results)
		succeeded, insufficient := 0, 0
		for err := range results {
			switch {
			case err == nil:
				succeeded++
			case errors.Is(err, model.ErrInsufficientShares):
				insufficient++
			default:
				t.Fatalf("concurrent reservation error=%v", err)
			}
		}
		if succeeded != 1 || insufficient != 1 {
			t.Fatalf("successful=%d insufficient=%d, want one each", succeeded, insufficient)
		}
		holding, err := repo.GetHolding(ctx, userID, symbol)
		if err != nil || holding.ReservedQuantity != 7 || holding.ReservedQuantity > holding.TotalQuantity {
			t.Fatalf("holding after concurrent reservations=%+v err=%v", holding, err)
		}
	})
}

func seedHolding(t *testing.T, db *gorm.DB, quantity int64) (uuid.UUID, string) {
	t.Helper()
	userID := uuid.New()
	symbol := "T" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", ""))[:12]
	holding := HoldingRecord{ID: uuid.New(), UserID: userID, Symbol: symbol, TotalQuantity: quantity, Version: 1}
	if err := db.Create(&holding).Error; err != nil {
		t.Fatalf("seed holding: %v", err)
	}
	return userID, symbol
}

package repository_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
	"github.com/hashinnadin/TradeCore/services/trading/migrations"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestRecordMatchPostgresAtomicAndIdempotent(t *testing.T) {
	db := openTradingExecutionTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo := repository.NewOrderRepository(db)
	executions := service.NewExecutionService(repo)
	userID := uuid.New()
	buy, sell := newExecutionTestOrders(userID, 10)
	if err := db.Create(&[]model.Order{buy, sell}).Error; err != nil {
		t.Fatalf("create execution order fixtures: %v", err)
	}
	cleanupExecutionFixtures(t, db, []uuid.UUID{buy.ID, sell.ID})

	firstRequest := service.RecordMatchRequest{
		ExecutionID: uuid.New(), Symbol: "INFY", BuyOrderID: buy.ID, SellOrderID: sell.ID,
		Quantity: 4, PricePaise: 1000,
	}
	first, err := executions.RecordMatch(ctx, firstRequest)
	if err != nil {
		t.Fatalf("record first partial match: %v", err)
	}
	if !first.Created || first.BuyOrder.FilledQuantity != 4 || first.SellOrder.FilledQuantity != 4 ||
		first.BuyOrder.Status != model.OrderStatusPartiallyFilled || first.SellOrder.Status != model.OrderStatusPartiallyFilled {
		t.Fatalf("first recorded match = %+v", first)
	}

	replayed, err := executions.RecordMatch(ctx, firstRequest)
	if err != nil || replayed.Created {
		t.Fatalf("duplicate match = %+v, err=%v; want idempotent replay", replayed, err)
	}

	secondRequest := service.RecordMatchRequest{
		ExecutionID: uuid.New(), Symbol: "INFY", BuyOrderID: buy.ID, SellOrderID: sell.ID,
		Quantity: 6, PricePaise: 1100,
	}
	second, err := executions.RecordMatch(ctx, secondRequest)
	if err != nil {
		t.Fatalf("record second partial match: %v", err)
	}
	if second.BuyOrder.Status != model.OrderStatusFilled || second.SellOrder.Status != model.OrderStatusFilled ||
		second.BuyOrder.FilledQuantity != 10 || second.SellOrder.FilledQuantity != 10 ||
		second.BuyOrder.AverageFillPricePaise == nil || *second.BuyOrder.AverageFillPricePaise != 1060 ||
		second.SellOrder.AverageFillPricePaise == nil || *second.SellOrder.AverageFillPricePaise != 1060 {
		t.Fatalf("fully matched order state = BUY %+v, SELL %+v", second.BuyOrder, second.SellOrder)
	}

	var eventCount, fillCount, settlementCount int64
	if err := db.Model(&model.ExecutionEvent{}).Where("id IN ?", []uuid.UUID{firstRequest.ExecutionID, secondRequest.ExecutionID}).Count(&eventCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Fill{}).Where("canonical_execution_id IN ?", []uuid.UUID{firstRequest.ExecutionID, secondRequest.ExecutionID}).Count(&fillCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.ExecutionSettlementOperation{}).Where("execution_id IN ?", []uuid.UUID{firstRequest.ExecutionID, secondRequest.ExecutionID}).Count(&settlementCount).Error; err != nil {
		t.Fatal(err)
	}
	if eventCount != 2 || fillCount != 4 || settlementCount != 8 {
		t.Fatalf("persisted rows: events=%d fills=%d settlement intents=%d; want 2, 4, 8", eventCount, fillCount, settlementCount)
	}
}

func TestRecordMatchPostgresConcurrentAttemptsCannotOverfill(t *testing.T) {
	db := openTradingExecutionTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	buy, sell := newExecutionTestOrders(uuid.New(), 10)
	if err := db.Create(&[]model.Order{buy, sell}).Error; err != nil {
		t.Fatalf("create concurrent execution fixtures: %v", err)
	}
	cleanupExecutionFixtures(t, db, []uuid.UUID{buy.ID, sell.ID})
	executions := service.NewExecutionService(repository.NewOrderRepository(db))

	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := executions.RecordMatch(ctx, service.RecordMatchRequest{
				ExecutionID: uuid.New(), Symbol: "INFY", BuyOrderID: buy.ID, SellOrderID: sell.ID,
				Quantity: 6, PricePaise: 1000,
			})
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, service.ErrInvalidExecution) {
			t.Fatalf("unexpected concurrent execution error: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful concurrent matches = %d; want 1", successes)
	}
	var storedBuy, storedSell model.Order
	if err := db.First(&storedBuy, "id = ?", buy.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&storedSell, "id = ?", sell.ID).Error; err != nil {
		t.Fatal(err)
	}
	if storedBuy.FilledQuantity != 6 || storedSell.FilledQuantity != 6 {
		t.Fatalf("concurrent fills overfilled or diverged: BUY=%d SELL=%d", storedBuy.FilledQuantity, storedSell.FilledQuantity)
	}
}

func openTradingExecutionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	host, port := os.Getenv("TRADING_TEST_DB_HOST"), os.Getenv("TRADING_TEST_DB_PORT")
	user, password := os.Getenv("TRADING_TEST_DB_USER"), os.Getenv("TRADING_TEST_DB_PASSWORD")
	database, sslmode := os.Getenv("TRADING_TEST_DB_NAME"), os.Getenv("TRADING_TEST_DB_SSLMODE")
	if host == "" && port == "" && user == "" && password == "" && database == "" {
		t.Skip("Trading PostgreSQL integration test is not configured")
	}
	if host == "" || port == "" || user == "" || password == "" || database != "tradecore_order_test" {
		t.Fatal("Trading integration database configuration is incomplete or not the dedicated tradecore_order_test database")
	}
	if sslmode == "" {
		sslmode = "disable"
	}
	dsn := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=%s", host, port, user, password, database, sslmode)
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open Trading integration database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get Trading SQL connection: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping Trading integration database: %v", err)
	}
	if err := migrations.Apply(db); err != nil {
		t.Fatalf("apply Trading integration migrations: %v", err)
	}
	return db
}

func newExecutionTestOrders(userID uuid.UUID, quantity int64) (model.Order, model.Order) {
	buyLimit, sellLimit := int64(1200), int64(800)
	return model.Order{
		ID: uuid.New(), UserID: userID, IdempotencyKey: uuid.NewString(), RequestHash: uuid.NewString(),
		Symbol: "INFY", Side: model.OrderSideBuy, Type: model.OrderTypeLimit,
		TimeInForce: model.TimeInForceGTC, Status: model.OrderStatusOpen,
		Quantity: quantity, LimitPricePaise: &buyLimit, Version: 1,
	}, model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: uuid.NewString(), RequestHash: uuid.NewString(),
		Symbol: "INFY", Side: model.OrderSideSell, Type: model.OrderTypeLimit,
		TimeInForce: model.TimeInForceGTC, Status: model.OrderStatusOpen,
		Quantity: quantity, LimitPricePaise: &sellLimit, Version: 1,
	}
}

func cleanupExecutionFixtures(t *testing.T, db *gorm.DB, orderIDs []uuid.UUID) {
	t.Helper()
	if len(orderIDs) == 0 {
		return
	}
	t.Cleanup(func() {
		var events []model.ExecutionEvent
		if err := db.Where("buy_order_id IN ? OR sell_order_id IN ?", orderIDs, orderIDs).Find(&events).Error; err != nil {
			t.Errorf("find execution fixtures for cleanup: %v", err)
			return
		}
		executionIDs := make([]uuid.UUID, len(events))
		for i := range events {
			executionIDs[i] = events[i].ID
		}
		if len(executionIDs) > 0 {
			_ = db.Where("execution_id IN ?", executionIDs).Delete(&model.ExecutionSettlementOperation{}).Error
			_ = db.Where("canonical_execution_id IN ?", executionIDs).Delete(&model.Fill{}).Error
			_ = db.Where("id IN ?", executionIDs).Delete(&model.ExecutionEvent{}).Error
		}
		_ = db.Where("id IN ?", orderIDs).Delete(&model.Order{}).Error
	})
}

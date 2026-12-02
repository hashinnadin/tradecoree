package repository_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/internal/config"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
	"github.com/hashinnadin/TradeCore/services/trading/migrations"
	"gorm.io/gorm"
)

// This test exercises real PostgreSQL persistence only in the dedicated
// tradecore_order_test database. It never targets the application database.
func TestOrderServicePostgresPerFsistence(t *testing.T) {
	db := openTradingTestDatabase(t)
	repo := repository.NewOrderRepository(db)
	orders := service.NewOrderService(repo)
	ctx := context.Background()
	userID := uuid.New()
	assertOrderConstraintRejects(t, db, model.Order{
		ID: uuid.New(), UserID: userID, IdempotencyKey: "invalid-limit-" + uuid.NewString(),
		RequestHash: "constraint-test-hash", Symbol: "INFY", Side: model.OrderSideBuy,
		Type: model.OrderTypeLimit, Status: model.OrderStatusPending, Quantity: 1,
		TimeInForce: model.TimeInForceGTC, Version: 1,
	})
	assertOrderConstraintRejects(t, db, model.Order{
		ID: uuid.New(), UserID: userID, IdempotencyKey: "invalid-filled-status-" + uuid.NewString(),
		RequestHash: "constraint-test-hash", Symbol: "INFY", Side: model.OrderSideBuy,
		Type: model.OrderTypeMarket, Status: model.OrderStatusFilled, Quantity: 1,
		TimeInForce: model.TimeInForceGTC, Version: 1,
	})
	createdOrderIDs := make([]uuid.UUID, 0, 3)
	t.Cleanup(func() {
		if len(createdOrderIDs) == 0 {
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("order_id IN ?", createdOrderIDs).Delete(&model.WalletOperation{}).Error; err != nil {
				return err
			}
			if err := tx.Where("order_id IN ?", createdOrderIDs).Delete(&model.Fill{}).Error; err != nil {
				return err
			}
			return tx.Where("id IN ?", createdOrderIDs).Delete(&model.Order{}).Error
		}); err != nil {
			t.Errorf("clean up PostgreSQL fixtures: %v", err)
		}
	})

	expiredAt := time.Now().UTC().Add(-time.Second)
	expiredPending := model.Order{
		ID: uuid.New(), UserID: userID, IdempotencyKey: "expired-transition-" + uuid.NewString(),
		RequestHash: "expired-transition-test", Symbol: "INFY", Side: model.OrderSideBuy,
		Type: model.OrderTypeMarket, TimeInForce: model.TimeInForceGTD, ExpireAt: &expiredAt,
		Status: model.OrderStatusPending, Quantity: 1, Version: 1,
	}
	if err := db.Create(&expiredPending).Error; err != nil {
		t.Fatalf("create expired transition fixture: %v", err)
	}
	createdOrderIDs = append(createdOrderIDs, expiredPending.ID)
	if _, err := repo.TransitionOrderIfVersion(ctx, userID, expiredPending.ID, expiredPending.Version,
		expiredPending.Status, model.OrderStatusReserved); !errors.Is(err, repository.ErrOrderExpired) {
		t.Fatalf("expired order transition error = %v, want repository.ErrOrderExpired", err)
	}
	if err := db.Delete(&model.Order{}, "id = ?", expiredPending.ID).Error; err != nil {
		t.Fatalf("remove expired transition fixture: %v", err)
	}

	limitPrice := int64(1250)
	created, err := orders.CreateOrder(ctx, service.CreateOrderRequest{
		UserID: userID, IdempotencyKey: "postgres-persistence-main", Symbol: "INFY",
		Side: model.OrderSideBuy, Type: model.OrderTypeLimit, Quantity: 10,
		LimitPricePaise: &limitPrice, TimeInForce: model.TimeInForceGTC,
	})
	if err != nil {
		t.Fatalf("create order in PostgreSQL: %v", err)
	}
	createdOrderIDs = append(createdOrderIDs, created.ID)
	if created.Status != model.OrderStatusPending || created.Version != 1 {
		t.Fatalf("created order state = %s v%d, want PENDING v1", created.Status, created.Version)
	}

	loaded, err := orders.GetOrder(ctx, userID, created.ID)
	if err != nil || loaded.ID != created.ID || loaded.LimitPricePaise == nil || *loaded.LimitPricePaise != limitPrice {
		t.Fatalf("get persisted order = %+v, err %v", loaded, err)
	}
	history, err := orders.GetOrderHistory(ctx, userID, service.GetOrderHistoryRequest{
		Status: model.OrderStatusPending, Symbol: "INFY", Side: model.OrderSideBuy,
		Type: model.OrderTypeLimit, Limit: 20,
	})
	if err != nil || !containsOrder(history, created.ID) {
		t.Fatalf("filtered order history = %v, err %v", orderIDs(history), err)
	}

	// A repeated create with the same idempotency key and payload returns the
	// stored row instead of inserting a second order.
	repeated, err := orders.CreateOrder(ctx, service.CreateOrderRequest{
		UserID: userID, IdempotencyKey: "postgres-persistence-main", Symbol: "INFY",
		Side: model.OrderSideBuy, Type: model.OrderTypeLimit, Quantity: 10,
		LimitPricePaise: &limitPrice, TimeInForce: model.TimeInForceGTC,
	})
	if err != nil || repeated.ID != created.ID {
		t.Fatalf("idempotent create = %v, err %v; want original %s", repeated, err, created.ID)
	}

	newQuantity := int64(12)
	modified, err := orders.ModifyOrder(ctx, userID, created.ID, created.Version, service.ModifyOrderRequest{
		Quantity: &newQuantity,
	})
	if err != nil || modified.Quantity != newQuantity || modified.Version != 2 {
		t.Fatalf("modify order = %+v, err %v", modified, err)
	}
	if modified.UpdatedAt.IsZero() {
		t.Fatalf("modify order did not persist updated_at: %+v", modified)
	}
	var queuedReservation model.WalletOperation
	if err := db.Where("order_id = ? AND operation_type = ?", created.ID, model.WalletOperationReserve).First(&queuedReservation).Error; err != nil {
		t.Fatalf("load modified reservation intent: %v", err)
	}
	if queuedReservation.AmountPaise != 15000 || queuedReservation.Status != model.WalletOperationPending {
		t.Fatalf("modified reservation intent = amount %d status %s", queuedReservation.AmountPaise, queuedReservation.Status)
	}
	cancelled, err := orders.CancelOrder(ctx, userID, created.ID)
	if err != nil || cancelled.Status != model.OrderStatusCancelled || cancelled.Version != 3 {
		t.Fatalf("cancel order = %+v, err %v", cancelled, err)
	}
	if cancelled.ClosedAt == nil || cancelled.UpdatedAt.IsZero() {
		t.Fatalf("cancel order did not persist closed_at/updated_at: %+v", cancelled)
	}
	storedCancelled, err := repo.GetOrderByID(ctx, created.ID)
	if err != nil || storedCancelled.Status != model.OrderStatusCancelled || storedCancelled.Version != 3 {
		t.Fatalf("stored cancelled order = %+v, err %v", storedCancelled, err)
	}

	// Persist a partial execution and verify the fill row and aggregate are
	// committed together. Replaying the same execution must not add a fill.
	market, err := orders.CreateOrder(ctx, service.CreateOrderRequest{
		UserID: userID, IdempotencyKey: "postgres-persistence-fill", Symbol: "TCS",
		Side: model.OrderSideBuy, Type: model.OrderTypeMarket, Quantity: 10,
		TimeInForce: model.TimeInForceGTC,
	})
	if err != nil {
		t.Fatalf("create fill order: %v", err)
	}
	createdOrderIDs = append(createdOrderIDs, market.ID)
	reserved, err := orders.TransitionOrder(ctx, userID, market.ID, market.Version, model.OrderStatusReserved)
	if err != nil {
		t.Fatalf("reserve fill order: %v", err)
	}
	open, err := orders.TransitionOrder(ctx, userID, market.ID, reserved.Version, model.OrderStatusOpen)
	if err != nil {
		t.Fatalf("open fill order: %v", err)
	}
	if open.AcceptedAt == nil || open.UpdatedAt.IsZero() {
		t.Fatalf("open order did not persist accepted_at/updated_at: %+v", open)
	}
	fillRequest := service.RecordExecutionRequest{
		UserID: userID, OrderID: market.ID, ExecutionID: "postgres-persistence-exec",
		Quantity: 4, PricePaise: 1100,
	}
	partial, err := orders.RecordExecution(ctx, fillRequest)
	if err != nil || partial.Status != model.OrderStatusPartiallyFilled || partial.FilledQuantity != 4 || partial.Version != open.Version+1 {
		t.Fatalf("record partial execution = %+v, err %v", partial, err)
	}
	if partial.UpdatedAt.IsZero() {
		t.Fatalf("record execution did not persist updated_at: %+v", partial)
	}
	if partial.ClosedAt != nil {
		t.Fatalf("partial fill should not set closed_at: %+v", partial)
	}
	duplicate, err := orders.RecordExecution(ctx, fillRequest)
	if err != nil || duplicate.FilledQuantity != 4 || duplicate.Version != partial.Version {
		t.Fatalf("repeat execution = %+v, err %v", duplicate, err)
	}
	var fillCount int64
	if err := db.Model(&model.Fill{}).Where("order_id = ?", market.ID).Count(&fillCount).Error; err != nil || fillCount != 1 {
		t.Fatalf("persisted fill count = %d, err %v; want 1", fillCount, err)
	}
	var fill model.Fill
	if err := db.Where("order_id = ?", market.ID).First(&fill).Error; err != nil || fill.ExecutionID != fillRequest.ExecutionID || fill.Quantity != 4 || fill.PricePaise != 1100 {
		t.Fatalf("persisted fill = %+v, err %v", fill, err)
	}

	// Insert an already expired row so expiry uses PostgreSQL's clock without sleeping.
	expiry := time.Now().UTC().Add(-time.Second)
	expiring := model.Order{
		ID: uuid.New(), UserID: userID, IdempotencyKey: "postgres-persistence-expiry",
		RequestHash: "postgres-expiry-hash", Symbol: "WIPRO", Side: model.OrderSideSell,
		Type: model.OrderTypeMarket, TimeInForce: model.TimeInForceGTD, ExpireAt: &expiry,
		Status: model.OrderStatusPending, Quantity: 2, Version: 1,
	}
	if err := db.Create(&expiring).Error; err != nil {
		t.Fatalf("create expiring order: %v", err)
	}
	createdOrderIDs = append(createdOrderIDs, expiring.ID)
	expiredCount, err := orders.ExpireOrders(ctx, time.Now().UTC(), 10)
	if err != nil || expiredCount != 1 {
		t.Fatalf("expire order count = %d, err %v; want 1", expiredCount, err)
	}
	storedExpired, err := repo.GetOrderByID(ctx, expiring.ID)
	if err != nil || storedExpired.Status != model.OrderStatusExpired || storedExpired.Version != expiring.Version+1 {
		t.Fatalf("stored expired order = %+v, err %v", storedExpired, err)
	}
	if storedExpired.ClosedAt == nil || storedExpired.UpdatedAt.IsZero() {
		t.Fatalf("expire order did not persist closed_at/updated_at: %+v", storedExpired)
	}

	recovery, err := service.NewRecoveryService(repo, 2).Run(ctx)
	if err != nil {
		t.Fatalf("run PostgreSQL recovery: %v", err)
	}
	if recovery.ScannedOrders < 1 || recovery.CountsByStatus[model.OrderStatusPartiallyFilled] < 1 {
		t.Fatalf("recovery summary did not include partial order: %+v", recovery)
	}
	unchanged, err := repo.GetOrderByID(ctx, market.ID)
	if err != nil || unchanged.Status != model.OrderStatusPartiallyFilled || unchanged.Version != partial.Version || unchanged.FilledQuantity != 4 {
		t.Fatalf("recovery changed order state: %+v, err %v", unchanged, err)
	}
}

func openTradingTestDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	host := os.Getenv("TRADING_TEST_DB_HOST")
	port := os.Getenv("TRADING_TEST_DB_PORT")
	user := os.Getenv("TRADING_TEST_DB_USER")
	password := os.Getenv("TRADING_TEST_DB_PASSWORD")
	database := os.Getenv("TRADING_TEST_DB_NAME")
	sslmode := os.Getenv("TRADING_TEST_DB_SSLMODE")
	if host == "" && port == "" && user == "" && password == "" && database == "" {
		t.Skip("Trading PostgreSQL integration test is not configured")
	}

	if host == "" || port == "" || user == "" || password == "" || database != "tradecore_order_test" {
		t.Fatal("Trading integration database configuration is incomplete or not the dedicated tradecore_order_test database")
	}
	if sslmode == "" {
		sslmode = "disable"
	}
	t.Setenv("TRADING_DB_HOST", host)
	t.Setenv("TRADING_DB_PORT", port)
	t.Setenv("TRADING_DB_USER", user)
	t.Setenv("TRADING_DB_PASSWORD", password)
	t.Setenv("TRADING_DB_NAME", database)
	t.Setenv("TRADING_DB_SSLMODE", sslmode)
	db, err := config.ConnectDatabase()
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
		t.Fatalf("apply Trading test migrations: %v", err)
	}
	return db
}

func assertOrderConstraintRejects(t *testing.T, db *gorm.DB, order model.Order) {
	t.Helper()
	if err := db.Create(&order).Error; err == nil {
		t.Fatalf("database accepted invalid order fixture: status=%s type=%s limit=%v filled=%d/%d", order.Status, order.Type, order.LimitPricePaise, order.FilledQuantity, order.Quantity)
	}
}

func containsOrder(orders []model.Order, id uuid.UUID) bool {
	for _, order := range orders {
		if order.ID == id {
			return true
		}
	}
	return false
}

func orderIDs(orders []model.Order) []uuid.UUID {
	ids := make([]uuid.UUID, len(orders))
	for i := range orders {
		ids[i] = orders[i].ID
	}
	return ids
}

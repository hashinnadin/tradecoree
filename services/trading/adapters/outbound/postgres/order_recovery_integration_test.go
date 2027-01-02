package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	repository "github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/migrations"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// This test writes fixtures only to an explicitly named disposable database.
// It is skipped unless all TRADING_TEST_DB_* values are set.
func TestGetOrdersForRecoveryPostgres(t *testing.T) {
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
		t.Fatalf("apply Trading test migrations: %v", err)
	}

	prefix := uuid.NewString()
	createdAt := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Microsecond)
	partialAverage := int64(510)
	orders := []repository.Order{
		integrationOrder(prefix+"-pending", repository.OrderStatusPending, 10, 0, createdAt),
		integrationOrder(prefix+"-reserved", repository.OrderStatusReserved, 10, 0, createdAt),
		integrationOrder(prefix+"-open", repository.OrderStatusOpen, 10, 0, createdAt),
		integrationOrder(prefix+"-partial", repository.OrderStatusPartiallyFilled, 10, 3, createdAt),
		integrationOrder(prefix+"-filled", repository.OrderStatusFilled, 10, 10, createdAt),
		integrationOrder(prefix+"-cancelled", repository.OrderStatusCancelled, 10, 0, createdAt),
		integrationOrder(prefix+"-rejected", repository.OrderStatusRejected, 10, 0, createdAt),
		integrationOrder(prefix+"-expired", repository.OrderStatusExpired, 10, 0, createdAt),
	}
	orders[3].AverageFillPricePaise = &partialAverage
	fullAverage := int64(500)
	orders[4].AverageFillPricePaise = &fullAverage
	if err := db.Create(&orders).Error; err != nil {
		t.Fatalf("insert recovery fixtures: %v", err)
	}
	ids := make([]uuid.UUID, len(orders))
	for i := range orders {
		ids[i] = orders[i].ID
	}
	t.Cleanup(func() {
		_ = db.Where("order_id IN ?", ids).Delete(&repository.Fill{}).Error
		_ = db.Where("id IN ?", ids).Delete(&repository.Order{}).Error
	})
	fills := []repository.Fill{
		{ID: uuid.New(), ExecutionID: prefix + "-partial-exec", OrderID: orders[3].ID, Quantity: 3, PricePaise: 510, ExecutedAt: createdAt},
		{ID: uuid.New(), ExecutionID: prefix + "-filled-exec", OrderID: orders[4].ID, Quantity: 10, PricePaise: 500, ExecutedAt: createdAt},
	}
	if err := db.Create(&fills).Error; err != nil {
		t.Fatalf("insert recovery fill fixtures: %v", err)
	}

	// Start immediately before the fixture timestamp so page results are isolated
	// from the normal historical contents of the dedicated test database.
	cursor := repository.RecoveryCursor{CreatedAt: createdAt.Add(-time.Microsecond), ID: uuid.Nil, HasValue: true}
	orderRepo := repository.NewOrderRepository(db)
	var cutoff time.Time
	seen := make(map[uuid.UUID]repository.RecoveryOrderRecord)
	for {
		page, err := orderRepo.GetOrdersForRecovery(context.Background(), cutoff, cursor, 2)
		if err != nil {
			t.Fatalf("read recovery page: %v", err)
		}
		if cutoff.IsZero() {
			cutoff = page.Cutoff
		}
		for _, row := range page.Orders {
			if _, duplicate := seen[row.Order.ID]; duplicate {
				t.Fatalf("keyset pagination repeated order %s", row.Order.ID)
			}
			seen[row.Order.ID] = row
		}
		if len(page.Orders) < 2 {
			break
		}
		last := page.Orders[len(page.Orders)-1].Order
		cursor = repository.RecoveryCursor{CreatedAt: last.CreatedAt, ID: last.ID, HasValue: true}
	}
	for i := 0; i < 4; i++ {
		row, ok := seen[orders[i].ID]
		if !ok {
			t.Fatalf("active fixture status %s was not returned", orders[i].Status)
		}
		if row.Order.Status != orders[i].Status {
			t.Fatalf("status changed in recovery query: got %s want %s", row.Order.Status, orders[i].Status)
		}
	}
	for i := 4; i < len(orders); i++ {
		if _, ok := seen[orders[i].ID]; ok {
			t.Fatalf("terminal order %s was returned", orders[i].Status)
		}
	}
	if got := seen[orders[3].ID]; got.FillQuantity != "3" || got.FillCount != 1 {
		t.Fatalf("partial fill aggregate = quantity %q, count %d; want 3, 1", got.FillQuantity, got.FillCount)
	}
	if got := seen[orders[0].ID]; got.FillQuantity != "0" || got.FillCount != 0 {
		t.Fatalf("empty fill aggregate = quantity %q, count %d; want 0, 0", got.FillQuantity, got.FillCount)
	}

	var stored []repository.Order
	if err := db.Where("id IN ?", ids).Order("id").Find(&stored).Error; err != nil {
		t.Fatalf("reload recovery fixtures: %v", err)
	}
	if len(stored) != len(orders) {
		t.Fatalf("recovery changed fixture row count: got %d want %d", len(stored), len(orders))
	}
	for _, original := range orders {
		var current repository.Order
		if err := db.First(&current, "id = ?", original.ID).Error; err != nil {
			t.Fatalf("reload order %s: %v", original.ID, err)
		}
		if current.Status != original.Status || current.Version != original.Version || current.FilledQuantity != original.FilledQuantity {
			t.Fatalf("read-only recovery query changed order: before=%+v after=%+v", original, current)
		}
	}
}

func integrationOrder(key string, status repository.OrderStatus, quantity, filled int64, createdAt time.Time) repository.Order {
	return repository.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: key,
		RequestHash: "recovery-test-hash", Symbol: "INFY", Side: repository.OrderSideBuy,
		Type: repository.OrderTypeMarket, TimeInForce: repository.TimeInForceGTC,
		Status: status, Quantity: quantity, FilledQuantity: filled,
		CreatedAt: createdAt, UpdatedAt: createdAt, Version: 1,
	}
}

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	repository "github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/domain/matching/partition"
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
	executions := service.NewExecutionService(repository.NewExecutionPortAdapter(repo))
	symbol, claim := createExecutionPartitionClaim(t, db)
	userID := uuid.New()
	buy, sell := newExecutionTestOrders(userID, 10)
	buy.Symbol, sell.Symbol = symbol, symbol
	if err := db.Create(&[]repository.Order{buy, sell}).Error; err != nil {
		t.Fatalf("create execution order fixtures: %v", err)
	}
	cleanupExecutionFixtures(t, db, []uuid.UUID{buy.ID, sell.ID})

	firstRequest := service.RecordMatchRequest{
		ExecutionID: uuid.New(), Symbol: symbol, PartitionClaim: claim, BuyOrderID: buy.ID, SellOrderID: sell.ID,
		Quantity: 4, PricePaise: 1000,
	}
	first, err := executions.RecordMatch(ctx, firstRequest)
	if err != nil {
		t.Fatalf("record first partial match: %v", err)
	}
	if !first.Created || first.BuyOrder.FilledQuantity != 4 || first.SellOrder.FilledQuantity != 4 ||
		first.BuyOrder.Status != repository.OrderStatusPartiallyFilled || first.SellOrder.Status != repository.OrderStatusPartiallyFilled {
		t.Fatalf("first recorded match = %+v", first)
	}

	replayed, err := executions.RecordMatch(ctx, firstRequest)
	if err != nil || replayed.Created {
		t.Fatalf("duplicate match = %+v, err=%v; want idempotent replay", replayed, err)
	}

	secondRequest := service.RecordMatchRequest{
		ExecutionID: uuid.New(), Symbol: symbol, PartitionClaim: claim, BuyOrderID: buy.ID, SellOrderID: sell.ID,
		Quantity: 6, PricePaise: 1100,
	}
	second, err := executions.RecordMatch(ctx, secondRequest)
	if err != nil {
		t.Fatalf("record second partial match: %v", err)
	}
	if second.BuyOrder.Status != repository.OrderStatusFilled || second.SellOrder.Status != repository.OrderStatusFilled ||
		second.BuyOrder.FilledQuantity != 10 || second.SellOrder.FilledQuantity != 10 ||
		second.BuyOrder.AverageFillPricePaise == nil || *second.BuyOrder.AverageFillPricePaise != 1060 ||
		second.SellOrder.AverageFillPricePaise == nil || *second.SellOrder.AverageFillPricePaise != 1060 {
		t.Fatalf("fully matched order state = BUY %+v, SELL %+v", second.BuyOrder, second.SellOrder)
	}

	var eventCount, fillCount, settlementCount int64
	if err := db.Model(&repository.ExecutionEvent{}).Where("id IN ?", []uuid.UUID{firstRequest.ExecutionID, secondRequest.ExecutionID}).Count(&eventCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&repository.Fill{}).Where("canonical_execution_id IN ?", []uuid.UUID{firstRequest.ExecutionID, secondRequest.ExecutionID}).Count(&fillCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&repository.ExecutionSettlementOperation{}).Where("execution_id IN ?", []uuid.UUID{firstRequest.ExecutionID, secondRequest.ExecutionID}).Count(&settlementCount).Error; err != nil {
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
	symbol, claim := createExecutionPartitionClaim(t, db)
	buy.Symbol, sell.Symbol = symbol, symbol
	if err := db.Create(&[]repository.Order{buy, sell}).Error; err != nil {
		t.Fatalf("create concurrent execution fixtures: %v", err)
	}
	cleanupExecutionFixtures(t, db, []uuid.UUID{buy.ID, sell.ID})
	executions := service.NewExecutionService(repository.NewExecutionPortAdapter(repository.NewOrderRepository(db)))

	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := executions.RecordMatch(ctx, service.RecordMatchRequest{
				ExecutionID: uuid.New(), Symbol: symbol, PartitionClaim: claim, BuyOrderID: buy.ID, SellOrderID: sell.ID,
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
	var storedBuy, storedSell repository.Order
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

func TestRecordMatchPostgresPartitionFenceRejectsInvalidClaimsWithoutWrites(t *testing.T) {
	db := openTradingExecutionTestDB(t)
	ctx := context.Background()
	repo := repository.NewOrderRepository(db)
	executions := service.NewExecutionService(repository.NewExecutionPortAdapter(repo))

	for _, testCase := range []struct {
		name   string
		mutate func(*testing.T, domain.ExecutionPartitionClaim) domain.ExecutionPartitionClaim
		want   error
	}{
		{
			name: "wrong owner",
			mutate: func(_ *testing.T, claim domain.ExecutionPartitionClaim) domain.ExecutionPartitionClaim {
				claim.OwnerID = "another-owner"
				return claim
			},
			want: repository.ErrExecutionPartitionOwnershipLost,
		},
		{
			name: "wrong token",
			mutate: func(_ *testing.T, claim domain.ExecutionPartitionClaim) domain.ExecutionPartitionClaim {
				claim.FencingToken++
				return claim
			},
			want: repository.ErrExecutionPartitionOwnershipLost,
		},
		{
			name: "wrong partition for symbol",
			mutate: func(_ *testing.T, claim domain.ExecutionPartitionClaim) domain.ExecutionPartitionClaim {
				claim.PartitionID = (claim.PartitionID + 1) % partition.DefaultPartitionCount
				return claim
			},
			want: repository.ErrExecutionPartitionMismatch,
		},
		{
			name: "missing ownership row",
			mutate: func(t *testing.T, claim domain.ExecutionPartitionClaim) domain.ExecutionPartitionClaim {
				if err := db.Where("partition_id = ?", claim.PartitionID).Delete(&repository.PartitionOwnership{}).Error; err != nil {
					t.Fatalf("delete ownership fixture: %v", err)
				}
				return claim
			},
			want: repository.ErrExecutionPartitionOwnershipLost,
		},
		{
			name: "expired lease",
			mutate: func(t *testing.T, claim domain.ExecutionPartitionClaim) domain.ExecutionPartitionClaim {
				if err := db.Model(&repository.PartitionOwnership{}).Where("partition_id = ?", claim.PartitionID).
					Update("lease_until", gorm.Expr("clock_timestamp() - interval '1 second'")).Error; err != nil {
					t.Fatalf("expire ownership fixture: %v", err)
				}
				return claim
			},
			want: repository.ErrExecutionPartitionOwnershipLost,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			symbol, claim := createExecutionPartitionClaim(t, db)
			buy, sell := newExecutionTestOrders(uuid.New(), 5)
			buy.Symbol, sell.Symbol = symbol, symbol
			if err := db.Create(&[]repository.Order{buy, sell}).Error; err != nil {
				t.Fatalf("create order fixtures: %v", err)
			}
			cleanupExecutionFixtures(t, db, []uuid.UUID{buy.ID, sell.ID})
			claim = testCase.mutate(t, claim)
			request := service.RecordMatchRequest{
				ExecutionID: uuid.New(), Symbol: symbol, PartitionClaim: claim,
				BuyOrderID: buy.ID, SellOrderID: sell.ID, Quantity: 1, PricePaise: 1000,
			}
			if _, err := executions.RecordMatch(ctx, request); !errors.Is(err, testCase.want) {
				t.Fatalf("RecordMatch error = %v, want %v", err, testCase.want)
			}
			assertNoExecutionWrites(t, db, request)
		})
	}
}

func TestRecordMatchPostgresFenceTakeoverAndIdempotentRetry(t *testing.T) {
	db := openTradingExecutionTestDB(t)
	ctx := context.Background()
	repo := repository.NewOrderRepository(db)
	executions := service.NewExecutionService(repository.NewExecutionPortAdapter(repo))
	symbol, oldClaim := createExecutionPartitionClaim(t, db)
	buy, sell := newExecutionTestOrders(uuid.New(), 5)
	buy.Symbol, sell.Symbol = symbol, symbol
	if err := db.Create(&[]repository.Order{buy, sell}).Error; err != nil {
		t.Fatalf("create order fixtures: %v", err)
	}
	cleanupExecutionFixtures(t, db, []uuid.UUID{buy.ID, sell.ID})

	request := service.RecordMatchRequest{
		ExecutionID: uuid.New(), Symbol: symbol, PartitionClaim: oldClaim,
		BuyOrderID: buy.ID, SellOrderID: sell.ID, Quantity: 1, PricePaise: 1000,
	}
	first, err := executions.RecordMatch(ctx, request)
	if err != nil || !first.Created {
		t.Fatalf("first execution = %+v, error=%v", first, err)
	}
	if replay, err := executions.RecordMatch(ctx, request); err != nil || replay.Created {
		t.Fatalf("valid idempotent retry = %+v, error=%v", replay, err)
	}
	assertExecutionWriteCounts(t, db, request, 1, 2, 4)

	if err := db.Model(&repository.PartitionOwnership{}).Where("partition_id = ?", oldClaim.PartitionID).
		Update("lease_until", gorm.Expr("clock_timestamp() - interval '1 second'")).Error; err != nil {
		t.Fatalf("expire old ownership: %v", err)
	}
	newOwner := "execution-new-owner-" + uuid.NewString()
	newOwnership, err := repository.NewPartitionOwnershipRepository(db).
		AcquirePartition(ctx, oldClaim.PartitionID, newOwner, time.Minute)
	if err != nil {
		t.Fatalf("take over expired partition: %v", err)
	}
	newClaim := domain.ExecutionPartitionClaim{
		PartitionID: oldClaim.PartitionID, OwnerID: newOwner, FencingToken: newOwnership.FencingToken,
	}
	if newClaim.FencingToken != oldClaim.FencingToken+1 {
		t.Fatalf("new fencing token = %d, want %d", newClaim.FencingToken, oldClaim.FencingToken+1)
	}

	if _, err := executions.RecordMatch(ctx, request); !errors.Is(err, repository.ErrExecutionPartitionOwnershipLost) {
		t.Fatalf("stale idempotent retry error = %v, want lost ownership", err)
	}
	assertExecutionWriteCounts(t, db, request, 1, 2, 4)

	request.PartitionClaim = newClaim
	if replay, err := executions.RecordMatch(ctx, request); err != nil || replay.Created {
		t.Fatalf("new owner idempotent retry = %+v, error=%v", replay, err)
	}
	assertExecutionWriteCounts(t, db, request, 1, 2, 4)
}

func TestRecordMatchPostgresPartitionFenceSerializesLeaseTakeover(t *testing.T) {
	db := openTradingExecutionTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	symbol, claim := createExecutionPartitionClaimWithLease(t, db, 2*time.Second)
	buy, sell := newExecutionTestOrders(uuid.New(), 5)
	buy.Symbol, sell.Symbol = symbol, symbol
	if err := db.Create(&[]repository.Order{buy, sell}).Error; err != nil {
		t.Fatalf("create order fixtures: %v", err)
	}
	cleanupExecutionFixtures(t, db, []uuid.UUID{buy.ID, sell.ID})

	event := &repository.ExecutionEvent{
		ID: uuid.New(), Symbol: symbol, BuyOrderID: buy.ID, SellOrderID: sell.ID,
		Quantity: 1, PricePaise: 1000, NotionalPaise: 1000,
	}
	repo := repository.NewOrderRepository(db)
	updaterEntered := make(chan struct{})
	continueUpdate := make(chan struct{})
	recordResult := make(chan error, 1)
	go func() {
		_, err := repo.RecordMatch(ctx, event, claim, func(
			buyOrder, sellOrder *repository.Order,
			_ []repository.Fill,
			_ []repository.Fill,
			_ time.Time,
		) error {
			close(updaterEntered)
			<-continueUpdate
			for _, order := range []*repository.Order{buyOrder, sellOrder} {
				order.FilledQuantity++
				average := int64(1000)
				order.AverageFillPricePaise = &average
				order.Status = repository.OrderStatusPartiallyFilled
			}
			return nil
		})
		recordResult <- err
	}()
	select {
	case <-updaterEntered:
	case <-ctx.Done():
		t.Fatal("execution did not reach updater while holding ownership row lock")
	}

	time.Sleep(2100 * time.Millisecond)
	takeoverResult := make(chan error, 1)
	newOwner := "execution-takeover-" + uuid.NewString()
	go func() {
		_, err := repository.NewPartitionOwnershipRepository(db).
			AcquirePartition(ctx, claim.PartitionID, newOwner, time.Minute)
		takeoverResult <- err
	}()
	select {
	case err := <-takeoverResult:
		t.Fatalf("takeover passed the execution ownership row lock, error=%v", err)
	case <-time.After(75 * time.Millisecond):
	}

	close(continueUpdate)
	if err := <-recordResult; err != nil {
		t.Fatalf("execution with initially valid claim: %v", err)
	}
	if err := <-takeoverResult; err != nil {
		t.Fatalf("takeover after execution commit: %v", err)
	}
	var current repository.PartitionOwnership
	if err := db.First(&current, "partition_id = ?", claim.PartitionID).Error; err != nil {
		t.Fatal(err)
	}
	if current.OwnerID == nil || *current.OwnerID != newOwner || current.FencingToken != claim.FencingToken+1 {
		t.Fatalf("ownership after serialized takeover = %+v", current)
	}
}

func assertNoExecutionWrites(t *testing.T, db *gorm.DB, request service.RecordMatchRequest) {
	t.Helper()
	assertExecutionWriteCounts(t, db, request, 0, 0, 0)
	var buy, sell repository.Order
	if err := db.First(&buy, "id = ?", request.BuyOrderID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&sell, "id = ?", request.SellOrderID).Error; err != nil {
		t.Fatal(err)
	}
	if buy.FilledQuantity != 0 || sell.FilledQuantity != 0 {
		t.Fatalf("orders changed after rejected execution: BUY=%d SELL=%d", buy.FilledQuantity, sell.FilledQuantity)
	}
}

func assertExecutionWriteCounts(t *testing.T, db *gorm.DB, request service.RecordMatchRequest, events, fills, settlements int64) {
	t.Helper()
	var eventCount, fillCount, settlementCount int64
	if err := db.Model(&repository.ExecutionEvent{}).Where("id = ?", request.ExecutionID).Count(&eventCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&repository.Fill{}).Where("canonical_execution_id = ?", request.ExecutionID).Count(&fillCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&repository.ExecutionSettlementOperation{}).Where("execution_id = ?", request.ExecutionID).Count(&settlementCount).Error; err != nil {
		t.Fatal(err)
	}
	if eventCount != events || fillCount != fills || settlementCount != settlements {
		t.Fatalf("execution writes events=%d fills=%d settlements=%d, want %d/%d/%d",
			eventCount, fillCount, settlementCount, events, fills, settlements)
	}
}

func createExecutionPartitionClaim(t *testing.T, db *gorm.DB) (string, domain.ExecutionPartitionClaim) {
	return createExecutionPartitionClaimWithLease(t, db, time.Minute)
}

func createExecutionPartitionClaimWithLease(
	t *testing.T,
	db *gorm.DB,
	lease time.Duration,
) (string, domain.ExecutionPartitionClaim) {
	t.Helper()
	mapper := partition.NewDefaultMapper()
	partitionRepo := repository.NewPartitionOwnershipRepository(db)
	for attempt := 0; attempt < 256; attempt++ {
		symbol := "TEST" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", ""))[:12]
		partitionID, err := mapper.PartitionID(symbol)
		if err != nil {
			t.Fatal(err)
		}
		ownerID := "execution-test-" + uuid.NewString()
		ownership, err := partitionRepo.AcquirePartition(context.Background(), partitionID, ownerID, lease)
		if errors.Is(err, repository.ErrPartitionLeaseHeld) {
			continue
		}
		if err != nil {
			t.Fatalf("acquire execution test partition: %v", err)
		}
		claim := domain.ExecutionPartitionClaim{PartitionID: partitionID, OwnerID: ownerID, FencingToken: ownership.FencingToken}
		t.Cleanup(func() {
			if err := db.Where("partition_id = ?", partitionID).Delete(&repository.PartitionOwnership{}).Error; err != nil {
				t.Errorf("clean execution partition ownership fixture: %v", err)
			}
		})
		return symbol, claim
	}
	t.Fatal("could not acquire an unused test partition after 256 symbol attempts")
	return "", domain.ExecutionPartitionClaim{}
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

func newExecutionTestOrders(userID uuid.UUID, quantity int64) (repository.Order, repository.Order) {
	buyLimit, sellLimit := int64(1200), int64(800)
	return repository.Order{
		ID: uuid.New(), UserID: userID, IdempotencyKey: uuid.NewString(), RequestHash: uuid.NewString(),
		Symbol: "INFY", Side: repository.OrderSideBuy, Type: repository.OrderTypeLimit,
		TimeInForce: repository.TimeInForceGTC, Status: repository.OrderStatusOpen,
		Quantity: quantity, LimitPricePaise: &buyLimit, Version: 1,
	}, repository.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: uuid.NewString(), RequestHash: uuid.NewString(),
		Symbol: "INFY", Side: repository.OrderSideSell, Type: repository.OrderTypeLimit,
		TimeInForce: repository.TimeInForceGTC, Status: repository.OrderStatusOpen,
		Quantity: quantity, LimitPricePaise: &sellLimit, Version: 1,
	}
}

func cleanupExecutionFixtures(t *testing.T, db *gorm.DB, orderIDs []uuid.UUID) {
	t.Helper()
	if len(orderIDs) == 0 {
		return
	}
	t.Cleanup(func() {
		var events []repository.ExecutionEvent
		if err := db.Where("buy_order_id IN ? OR sell_order_id IN ?", orderIDs, orderIDs).Find(&events).Error; err != nil {
			t.Errorf("find execution fixtures for cleanup: %v", err)
			return
		}
		executionIDs := make([]uuid.UUID, len(events))
		for i := range events {
			executionIDs[i] = events[i].ID
		}
		if len(executionIDs) > 0 {
			_ = db.Where("execution_id IN ?", executionIDs).Delete(&repository.ExecutionSettlementOperation{}).Error
			_ = db.Where("canonical_execution_id IN ?", executionIDs).Delete(&repository.Fill{}).Error
			_ = db.Where("id IN ?", executionIDs).Delete(&repository.ExecutionEvent{}).Error
		}
		_ = db.Where("id IN ?", orderIDs).Delete(&repository.Order{}).Error
	})
}

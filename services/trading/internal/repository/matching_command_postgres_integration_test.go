package repository_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/internal/matching/partition"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
	"gorm.io/gorm"
)

func TestMatchingCommandPostgresAtomicActivationAndDuplicatePrevention(t *testing.T) {
	db := openTradingTestDatabase(t)
	orders := repository.NewOrderRepository(db)
	walletOperations := repository.NewWalletOperationRepository(db)
	orderService := service.NewOrderService(orders)
	ctx := context.Background()
	userID := uuid.New()
	orderIDs := make([]uuid.UUID, 0, 2)
	t.Cleanup(func() {
		if len(orderIDs) == 0 {
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("order_id IN ?", orderIDs).Delete(&model.MatchingCommand{}).Error; err != nil {
				return err
			}
			if err := tx.Where("order_id IN ?", orderIDs).Delete(&model.WalletOperation{}).Error; err != nil {
				return err
			}
			return tx.Where("id IN ?", orderIDs).Delete(&model.Order{}).Error
		}); err != nil {
			t.Errorf("clean up matching command fixtures: %v", err)
		}
	})

	price := int64(1250)
	order, err := orderService.CreateOrder(ctx, service.CreateOrderRequest{
		UserID: userID, IdempotencyKey: "matching-command-atomic-" + uuid.NewString(),
		Symbol: "INFY", Side: model.OrderSideBuy, Type: model.OrderTypeLimit,
		Quantity: 4, LimitPricePaise: &price,
	})
	if err != nil {
		t.Fatalf("create LIMIT BUY order: %v", err)
	}
	orderIDs = append(orderIDs, order.ID)
	claimed, err := walletOperations.ClaimNext(ctx, time.Minute)
	if err != nil || claimed == nil || claimed.OrderID != order.ID {
		t.Fatalf("claim Wallet reservation: command=%+v error=%v", claimed, err)
	}
	if err := walletOperations.CompleteReservation(ctx, claimed); err != nil {
		t.Fatalf("complete Wallet reservation and activate: %v", err)
	}
	storedOrder, err := orders.GetOrderByID(ctx, order.ID)
	if err != nil || storedOrder.Status != model.OrderStatusOpen || storedOrder.AcceptedAt == nil {
		t.Fatalf("activated LIMIT BUY order = %+v, error=%v", storedOrder, err)
	}
	var storedCommand model.MatchingCommand
	if err := db.Where("order_id = ?", order.ID).First(&storedCommand).Error; err != nil {
		t.Fatalf("load matching command committed with OPEN order: %v", err)
	}
	wantPartitionID, err := partition.NewDefaultMapper().PartitionID(order.Symbol)
	if err != nil {
		t.Fatal(err)
	}
	if storedCommand.Status != model.MatchingCommandPending || storedCommand.Symbol != order.Symbol || storedCommand.PartitionID != wantPartitionID {
		t.Fatalf("matching command after activation = %+v", storedCommand)
	}

	if err := walletOperations.CompleteReservation(ctx, claimed); err != nil {
		t.Fatalf("retry completed reservation: %v", err)
	}
	var commandCount int64
	if err := db.Model(&model.MatchingCommand{}).Where("order_id = ?", order.ID).Count(&commandCount).Error; err != nil || commandCount != 1 {
		t.Fatalf("matching commands after retry = %d, error=%v", commandCount, err)
	}
	duplicate := model.MatchingCommand{ID: uuid.New(), OrderID: order.ID, Symbol: order.Symbol, PartitionID: wantPartitionID, Status: model.MatchingCommandPending}
	if err := db.Create(&duplicate).Error; err == nil {
		t.Fatal("duplicate command for an order unexpectedly inserted")
	}

	// A conflicting command row forces the activation transaction's insert to
	// fail. The order and Wallet operation must both retain their prior state.
	rollbackOrder := &model.Order{
		ID: uuid.New(), UserID: userID, IdempotencyKey: "matching-command-rollback-" + uuid.NewString(),
		RequestHash: "matching-command-integration-test", Symbol: "TCS", Side: model.OrderSideBuy,
		Type: model.OrderTypeLimit, TimeInForce: model.TimeInForceGTC, Status: model.OrderStatusPending,
		Quantity: 2, LimitPricePaise: &price, Version: 1,
	}
	rollbackOperation := &model.WalletOperation{
		ID: uuid.New(), OrderID: rollbackOrder.ID, UserID: userID, Type: model.WalletOperationReserve,
		Status: model.WalletOperationPending, AmountPaise: 2 * price,
		IdempotencyKey: "order:" + rollbackOrder.ID.String() + ":reserve", AvailableAt: time.Now().UTC(),
	}
	if err := orders.CreateOrderWithWalletOperation(ctx, rollbackOrder, rollbackOperation); err != nil {
		t.Fatalf("create rollback fixture: %v", err)
	}
	orderIDs = append(orderIDs, rollbackOrder.ID)
	rollbackPartitionID, err := partition.NewDefaultMapper().PartitionID(rollbackOrder.Symbol)
	if err != nil {
		t.Fatal(err)
	}
	conflict := model.MatchingCommand{ID: uuid.New(), OrderID: rollbackOrder.ID, Symbol: rollbackOrder.Symbol, PartitionID: rollbackPartitionID, Status: model.MatchingCommandPending}
	if err := db.Create(&conflict).Error; err != nil {
		t.Fatalf("create command conflict fixture: %v", err)
	}
	rollbackClaim, err := walletOperations.ClaimNext(ctx, time.Minute)
	if err != nil || rollbackClaim == nil || rollbackClaim.OrderID != rollbackOrder.ID {
		t.Fatalf("claim rollback reservation: command=%+v error=%v", rollbackClaim, err)
	}
	if err := walletOperations.CompleteReservation(ctx, rollbackClaim); err == nil {
		t.Fatal("activation with duplicate matching command unexpectedly succeeded")
	}
	rolledBackOrder, err := orders.GetOrderByID(ctx, rollbackOrder.ID)
	if err != nil || rolledBackOrder.Status != model.OrderStatusPending || rolledBackOrder.Version != 1 || rolledBackOrder.ReservedCashPaise != 0 {
		t.Fatalf("order after command insert failure = %+v, error=%v", rolledBackOrder, err)
	}
	var rolledBackOperation model.WalletOperation
	if err := db.First(&rolledBackOperation, "id = ?", rollbackOperation.ID).Error; err != nil {
		t.Fatalf("load Wallet operation after rollback: %v", err)
	}
	if rolledBackOperation.Status != model.WalletOperationProcessing || rolledBackOperation.ClaimToken == nil {
		t.Fatalf("Wallet operation after activation rollback = %+v", rolledBackOperation)
	}

	reservedOrder := model.Order{
		ID: uuid.New(), UserID: userID, IdempotencyKey: "matching-command-direct-transition-" + uuid.NewString(),
		RequestHash: "matching-command-integration-test", Symbol: "TCS", Side: model.OrderSideBuy,
		Type: model.OrderTypeLimit, TimeInForce: model.TimeInForceGTC, Status: model.OrderStatusReserved,
		Quantity: 2, LimitPricePaise: &price, ReservedCashPaise: 2 * price, Version: 2,
	}
	if err := db.Create(&reservedOrder).Error; err != nil {
		t.Fatalf("create direct transition fixture: %v", err)
	}
	orderIDs = append(orderIDs, reservedOrder.ID)
	updated, err := orders.TransitionOrderIfVersion(ctx, userID, reservedOrder.ID, reservedOrder.Version, model.OrderStatusReserved, model.OrderStatusOpen)
	if err != nil || !updated {
		t.Fatalf("open order through versioned transition = %t, error=%v", updated, err)
	}
	var transitionCommand model.MatchingCommand
	if err := db.Where("order_id = ?", reservedOrder.ID).First(&transitionCommand).Error; err != nil {
		t.Fatalf("load command from versioned activation path: %v", err)
	}
	wantTransitionPartitionID, err := partition.NewDefaultMapper().PartitionID(reservedOrder.Symbol)
	if err != nil {
		t.Fatal(err)
	}
	if transitionCommand.PartitionID != wantTransitionPartitionID {
		t.Fatalf("transition command partition ID = %d, want %d", transitionCommand.PartitionID, wantTransitionPartitionID)
	}
}

func TestMatchingCommandPostgresConcurrentClaimAndStaleToken(t *testing.T) {
	db := openTradingTestDatabase(t)
	commandRepo := repository.NewMatchingCommandRepository(db)
	ctx := context.Background()
	const commandCount = 8
	cleanupPreviousMatchingCommandClaimFixtures(t, db)
	orderIDs := make([]uuid.UUID, 0, commandCount+1)
	t.Cleanup(func() {
		if len(orderIDs) == 0 {
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("order_id IN ?", orderIDs).Delete(&model.MatchingCommand{}).Error; err != nil {
				return err
			}
			return tx.Where("id IN ?", orderIDs).Delete(&model.Order{}).Error
		}); err != nil {
			t.Errorf("clean up claim fixtures: %v", err)
		}
	})

	expectedCommandIDs := make(map[uuid.UUID]struct{}, commandCount)
	for i := 0; i < commandCount; i++ {
		commandID := createMatchingCommandFixture(t, db, &orderIDs, "claim")
		expectedCommandIDs[commandID] = struct{}{}
	}
	var wait sync.WaitGroup
	claimedIDs := make(chan uuid.UUID, commandCount)
	errorsFound := make(chan error, commandCount)
	for i := 0; i < commandCount; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			command, err := commandRepo.ClaimNext(ctx, time.Minute)
			if err != nil {
				errorsFound <- err
				return
			}
			if command == nil || command.ClaimToken == nil || command.Status != model.MatchingCommandProcessing {
				errorsFound <- errors.New("claim returned no processing command or token")
				return
			}
			claimedIDs <- command.ID
		}()
	}
	wait.Wait()
	close(claimedIDs)
	close(errorsFound)
	for err := range errorsFound {
		t.Errorf("concurrent claim: %v", err)
	}
	uniqueClaims := make(map[uuid.UUID]struct{}, commandCount)
	for id := range claimedIDs {
		if _, belongsToFixture := expectedCommandIDs[id]; !belongsToFixture {
			t.Errorf("ClaimNext returned command %s outside this test's fixtures", id)
		}
		uniqueClaims[id] = struct{}{}
	}
	if len(uniqueClaims) != commandCount {
		t.Fatalf("unique concurrently claimed commands = %d, want %d", len(uniqueClaims), commandCount)
	}
	if command, err := commandRepo.ClaimNext(ctx, time.Minute); err != nil || command != nil {
		t.Fatalf("claim after all commands leased = %+v, error=%v", command, err)
	}

	staleFixtureCommandID := createMatchingCommandFixture(t, db, &orderIDs, "stale")
	oldClaim, err := commandRepo.ClaimNext(ctx, time.Minute)
	if err != nil || oldClaim == nil || oldClaim.ID != staleFixtureCommandID {
		t.Fatalf("first stale-token claim = %+v, error=%v", oldClaim, err)
	}
	if err := db.Model(&model.MatchingCommand{}).Where("id = ?", oldClaim.ID).
		Update("locked_until", gorm.Expr("clock_timestamp() - interval '1 second'")).Error; err != nil {
		t.Fatalf("expire command lease: %v", err)
	}
	newClaim, err := commandRepo.ClaimNext(ctx, time.Minute)
	if err != nil || newClaim == nil || newClaim.ID != oldClaim.ID || newClaim.OrderID != oldClaim.OrderID || newClaim.Attempts != oldClaim.Attempts+1 {
		t.Fatalf("reclaim expired lease = %+v, error=%v", newClaim, err)
	}
	if err := commandRepo.Complete(ctx, oldClaim); !errors.Is(err, repository.ErrMatchingCommandClaimLost) {
		t.Fatalf("stale completion error = %v, want claim lost", err)
	}
	if err := commandRepo.Retry(ctx, oldClaim, "STALE", 0); !errors.Is(err, repository.ErrMatchingCommandClaimLost) {
		t.Fatalf("stale retry error = %v, want claim lost", err)
	}
	if err := commandRepo.Fail(ctx, oldClaim, "STALE"); !errors.Is(err, repository.ErrMatchingCommandClaimLost) {
		t.Fatalf("stale failure error = %v, want claim lost", err)
	}
	if err := commandRepo.Complete(ctx, newClaim); err != nil {
		t.Fatalf("complete current claim: %v", err)
	}
}

func createMatchingCommandFixture(t *testing.T, db *gorm.DB, orderIDs *[]uuid.UUID, key string) uuid.UUID {
	t.Helper()
	orderID, userID := uuid.New(), uuid.New()
	price := int64(100)
	fixtureTime := time.Date(1, time.January, 1, 0, 0, 0, 0, time.UTC)
	acceptedAt := time.Now().UTC()
	order := model.Order{
		ID: orderID, UserID: userID, IdempotencyKey: "matching-command-claim-fixture-" + key + "-" + uuid.NewString(),
		RequestHash: "matching-command-claim-test", Symbol: "INFY", Side: model.OrderSideBuy,
		Type: model.OrderTypeLimit, TimeInForce: model.TimeInForceGTC, Status: model.OrderStatusOpen,
		Quantity: 1, LimitPricePaise: &price, ReservedCashPaise: 100, AcceptedAt: &acceptedAt, Version: 3,
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create matching command order fixture: %v", err)
	}
	command := model.MatchingCommand{
		ID: uuid.New(), OrderID: orderID, Symbol: order.Symbol,
		PartitionID: func() int {
			id, err := partition.NewDefaultMapper().PartitionID(order.Symbol)
			if err != nil {
				t.Fatalf("map matching command fixture symbol: %v", err)
			}
			return id
		}(),
		Status:      model.MatchingCommandPending,
		AvailableAt: fixtureTime, CreatedAt: fixtureTime, UpdatedAt: fixtureTime,
	}
	if err := db.Create(&command).Error; err != nil {
		t.Fatalf("create matching command fixture: %v", err)
	}
	*orderIDs = append(*orderIDs, orderID)
	return command.ID
}

func cleanupPreviousMatchingCommandClaimFixtures(t *testing.T, db *gorm.DB) {
	t.Helper()
	const prefix = "matching-command-claim-fixture-%"
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`DELETE FROM matching_commands
			WHERE order_id IN (SELECT id FROM orders WHERE idempotency_key LIKE ?)`, prefix).Error; err != nil {
			return err
		}
		return tx.Where("idempotency_key LIKE ?", prefix).Delete(&model.Order{}).Error
	}); err != nil {
		t.Fatalf("clean previous matching command claim fixtures: %v", err)
	}
}

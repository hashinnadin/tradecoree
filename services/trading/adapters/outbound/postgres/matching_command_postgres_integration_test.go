package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	repository "github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/domain/matching/partition"
	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func TestMatchingCommandPostgresAtomicActivationAndDuplicatePrevention(t *testing.T) {
	db := openTradingTestDatabase(t)
	orders := repository.NewOrderRepository(db)
	walletOperations := repository.NewWalletOperationRepository(db)
	orderService := service.NewOrderService(repository.NewOrderPortAdapter(orders))
	ctx := context.Background()
	userID := uuid.New()
	orderIDs := make([]uuid.UUID, 0, 2)
	t.Cleanup(func() {
		if len(orderIDs) == 0 {
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("order_id IN ?", orderIDs).Delete(&repository.MatchingCommand{}).Error; err != nil {
				return err
			}
			if err := tx.Where("order_id IN ?", orderIDs).Delete(&repository.WalletOperation{}).Error; err != nil {
				return err
			}
			return tx.Where("id IN ?", orderIDs).Delete(&repository.Order{}).Error
		}); err != nil {
			t.Errorf("clean up matching command fixtures: %v", err)
		}
	})

	price := int64(1250)
	order, err := orderService.CreateOrder(ctx, service.CreateOrderRequest{
		UserID: userID, IdempotencyKey: "matching-command-atomic-" + uuid.NewString(),
		Symbol: "INFY", Side: repository.OrderSideBuy, Type: repository.OrderTypeLimit,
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
	if err != nil || storedOrder.Status != repository.OrderStatusOpen || storedOrder.AcceptedAt == nil {
		t.Fatalf("activated LIMIT BUY order = %+v, error=%v", storedOrder, err)
	}
	var storedCommand repository.MatchingCommand
	if err := db.Where("order_id = ?", order.ID).First(&storedCommand).Error; err != nil {
		t.Fatalf("load matching command committed with OPEN order: %v", err)
	}
	wantPartitionID, err := partition.NewDefaultMapper().PartitionID(order.Symbol)
	if err != nil {
		t.Fatal(err)
	}
	if storedCommand.Status != repository.MatchingCommandPending || storedCommand.Symbol != order.Symbol || storedCommand.PartitionID != wantPartitionID {
		t.Fatalf("matching command after activation = %+v", storedCommand)
	}

	if err := walletOperations.CompleteReservation(ctx, claimed); err != nil {
		t.Fatalf("retry completed reservation: %v", err)
	}
	var commandCount int64
	if err := db.Model(&repository.MatchingCommand{}).Where("order_id = ?", order.ID).Count(&commandCount).Error; err != nil || commandCount != 1 {
		t.Fatalf("matching commands after retry = %d, error=%v", commandCount, err)
	}
	duplicate := repository.MatchingCommand{ID: uuid.New(), OrderID: order.ID, Symbol: order.Symbol, PartitionID: wantPartitionID, Status: repository.MatchingCommandPending}
	if err := db.Create(&duplicate).Error; err == nil {
		t.Fatal("duplicate command for an order unexpectedly inserted")
	}

	// A conflicting command row forces the activation transaction's insert to
	// fail. The order and Wallet operation must both retain their prior state.
	rollbackOrder := &repository.Order{
		ID: uuid.New(), UserID: userID, IdempotencyKey: "matching-command-rollback-" + uuid.NewString(),
		RequestHash: "matching-command-integration-test", Symbol: "TCS", Side: repository.OrderSideBuy,
		Type: repository.OrderTypeLimit, TimeInForce: repository.TimeInForceGTC, Status: repository.OrderStatusPending,
		Quantity: 2, LimitPricePaise: &price, Version: 1,
	}
	rollbackOperation := &repository.WalletOperation{
		ID: uuid.New(), OrderID: rollbackOrder.ID, UserID: userID, Type: repository.WalletOperationReserve,
		Status: repository.WalletOperationPending, AmountPaise: 2 * price,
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
	conflict := repository.MatchingCommand{ID: uuid.New(), OrderID: rollbackOrder.ID, Symbol: rollbackOrder.Symbol, PartitionID: rollbackPartitionID, Status: repository.MatchingCommandPending}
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
	if err != nil || rolledBackOrder.Status != repository.OrderStatusPending || rolledBackOrder.Version != 1 || rolledBackOrder.ReservedCashPaise != 0 {
		t.Fatalf("order after command insert failure = %+v, error=%v", rolledBackOrder, err)
	}
	var rolledBackOperation repository.WalletOperation
	if err := db.First(&rolledBackOperation, "id = ?", rollbackOperation.ID).Error; err != nil {
		t.Fatalf("load Wallet operation after rollback: %v", err)
	}
	if rolledBackOperation.Status != repository.WalletOperationProcessing || rolledBackOperation.ClaimToken == nil {
		t.Fatalf("Wallet operation after activation rollback = %+v", rolledBackOperation)
	}

	reservedOrder := repository.Order{
		ID: uuid.New(), UserID: userID, IdempotencyKey: "matching-command-direct-transition-" + uuid.NewString(),
		RequestHash: "matching-command-integration-test", Symbol: "TCS", Side: repository.OrderSideBuy,
		Type: repository.OrderTypeLimit, TimeInForce: repository.TimeInForceGTC, Status: repository.OrderStatusReserved,
		Quantity: 2, LimitPricePaise: &price, ReservedCashPaise: 2 * price, Version: 2,
	}
	if err := db.Create(&reservedOrder).Error; err != nil {
		t.Fatalf("create direct transition fixture: %v", err)
	}
	orderIDs = append(orderIDs, reservedOrder.ID)
	updated, err := orders.TransitionOrderIfVersion(ctx, userID, reservedOrder.ID, reservedOrder.Version, repository.OrderStatusReserved, repository.OrderStatusOpen)
	if err != nil || !updated {
		t.Fatalf("open order through versioned transition = %t, error=%v", updated, err)
	}
	var transitionCommand repository.MatchingCommand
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
	partitionClaim := acquireMatchingCommandPartition(t, db, "INFY", time.Minute)
	orderIDs := make([]uuid.UUID, 0, commandCount+1)
	t.Cleanup(func() {
		if len(orderIDs) == 0 {
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("order_id IN ?", orderIDs).Delete(&repository.MatchingCommand{}).Error; err != nil {
				return err
			}
			return tx.Where("id IN ?", orderIDs).Delete(&repository.Order{}).Error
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
			command, err := commandRepo.ClaimNext(ctx, partitionClaim.PartitionID, partitionClaim.OwnerID, partitionClaim.FencingToken, time.Minute)
			if err != nil {
				errorsFound <- err
				return
			}
			if command == nil || command.ClaimToken == nil || command.Status != repository.MatchingCommandProcessing {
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
	if command, err := commandRepo.ClaimNext(ctx, partitionClaim.PartitionID, partitionClaim.OwnerID, partitionClaim.FencingToken, time.Minute); err != nil || command != nil {
		t.Fatalf("claim after all commands leased = %+v, error=%v", command, err)
	}

	staleFixtureCommandID := createMatchingCommandFixture(t, db, &orderIDs, "stale")
	oldClaim, err := commandRepo.ClaimNext(ctx, partitionClaim.PartitionID, partitionClaim.OwnerID, partitionClaim.FencingToken, time.Minute)
	if err != nil || oldClaim == nil || oldClaim.ID != staleFixtureCommandID {
		t.Fatalf("first stale-token claim = %+v, error=%v", oldClaim, err)
	}
	if err := db.Model(&repository.MatchingCommand{}).Where("id = ?", oldClaim.ID).
		Update("locked_until", gorm.Expr("clock_timestamp() - interval '1 second'")).Error; err != nil {
		t.Fatalf("expire command lease: %v", err)
	}
	if err := commandRepo.Complete(ctx, oldClaim); !errors.Is(err, repository.ErrMatchingCommandClaimLost) {
		t.Fatalf("expired-token completion before reclaim = %v, want claim lost", err)
	}
	if err := commandRepo.Retry(ctx, oldClaim, "EXPIRED", 0); !errors.Is(err, repository.ErrMatchingCommandClaimLost) {
		t.Fatalf("expired-token retry before reclaim = %v, want claim lost", err)
	}
	if err := commandRepo.Fail(ctx, oldClaim, "EXPIRED"); !errors.Is(err, repository.ErrMatchingCommandClaimLost) {
		t.Fatalf("expired-token failure before reclaim = %v, want claim lost", err)
	}
	var expiredBeforeReclaim repository.MatchingCommand
	if err := db.First(&expiredBeforeReclaim, "id = ?", oldClaim.ID).Error; err != nil {
		t.Fatal(err)
	}
	if expiredBeforeReclaim.Status != repository.MatchingCommandProcessing || expiredBeforeReclaim.Attempts != oldClaim.Attempts ||
		expiredBeforeReclaim.ClaimToken == nil || *expiredBeforeReclaim.ClaimToken != *oldClaim.ClaimToken {
		t.Fatalf("expired claim was modified before reclaim: %+v", expiredBeforeReclaim)
	}
	newClaim, err := commandRepo.ClaimNext(ctx, partitionClaim.PartitionID, partitionClaim.OwnerID, partitionClaim.FencingToken, time.Minute)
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

func TestMatchingCommandPostgresPartitionScopedClaimsAndDifferentPartitions(t *testing.T) {
	db := openTradingTestDatabase(t)
	commandRepo := repository.NewMatchingCommandRepository(db)
	ctx := context.Background()
	symbolA, symbolB := symbolsForDifferentPartitions(t)
	claimA := acquireMatchingCommandPartition(t, db, symbolA, time.Minute)
	claimB := acquireMatchingCommandPartition(t, db, symbolB, time.Minute)
	orderIDs := make([]uuid.UUID, 0, 2)
	t.Cleanup(func() { cleanupMatchingCommandFixtures(t, db, orderIDs) })
	commandA := createMatchingCommandFixtureForSymbol(t, db, &orderIDs, "partition-a", symbolA)
	commandB := createMatchingCommandFixtureForSymbol(t, db, &orderIDs, "partition-b", symbolB)

	claim, err := commandRepo.ClaimNext(ctx, claimA.PartitionID, "wrong-owner", claimA.FencingToken, time.Minute)
	if claim != nil || !errors.Is(err, repository.ErrMatchingCommandPartitionOwnershipLost) {
		t.Fatalf("wrong-owner claim = %+v, %v; want ownership lost", claim, err)
	}
	claim, err = commandRepo.ClaimNext(ctx, claimA.PartitionID, claimA.OwnerID, claimA.FencingToken+1, time.Minute)
	if claim != nil || !errors.Is(err, repository.ErrMatchingCommandPartitionOwnershipLost) {
		t.Fatalf("wrong-token claim = %+v, %v; want ownership lost", claim, err)
	}
	assertMatchingCommandUnchanged(t, db, commandA)

	start := make(chan struct{})
	results := make(chan struct {
		partitionID int
		command     *repository.MatchingCommand
		err         error
	}, 2)
	for _, ownerClaim := range []domain.ExecutionPartitionClaim{claimA, claimB} {
		ownerClaim := ownerClaim
		go func() {
			<-start
			command, claimErr := commandRepo.ClaimNext(ctx, ownerClaim.PartitionID, ownerClaim.OwnerID, ownerClaim.FencingToken, time.Minute)
			results <- struct {
				partitionID int
				command     *repository.MatchingCommand
				err         error
			}{ownerClaim.PartitionID, command, claimErr}
		}()
	}
	close(start)
	claimedByPartition := map[int]uuid.UUID{}
	for i := 0; i < 2; i++ {
		result := <-results
		if result.err != nil || result.command == nil {
			t.Fatalf("partition %d claim = %+v, %v", result.partitionID, result.command, result.err)
		}
		claimedByPartition[result.partitionID] = result.command.ID
	}
	if claimedByPartition[claimA.PartitionID] != commandA || claimedByPartition[claimB.PartitionID] != commandB {
		t.Fatalf("partition claims = %v, want %d:%s and %d:%s", claimedByPartition,
			claimA.PartitionID, commandA, claimB.PartitionID, commandB)
	}
}

func TestMatchingCommandPostgresRejectsExpiredAndMissingPartitionOwnership(t *testing.T) {
	db := openTradingTestDatabase(t)
	commandRepo := repository.NewMatchingCommandRepository(db)
	ctx := context.Background()
	claim := acquireMatchingCommandPartition(t, db, "INFY", time.Minute)
	orderIDs := make([]uuid.UUID, 0, 1)
	t.Cleanup(func() { cleanupMatchingCommandFixtures(t, db, orderIDs) })
	commandID := createMatchingCommandFixture(t, db, &orderIDs, "partition-lease")
	if err := db.Model(&repository.PartitionOwnership{}).Where("partition_id = ?", claim.PartitionID).
		Update("lease_until", gorm.Expr("clock_timestamp() - interval '1 second'")).Error; err != nil {
		t.Fatalf("expire partition ownership: %v", err)
	}
	if command, err := commandRepo.ClaimNext(ctx, claim.PartitionID, claim.OwnerID, claim.FencingToken, time.Minute); command != nil || !errors.Is(err, repository.ErrMatchingCommandPartitionOwnershipLost) {
		t.Fatalf("expired partition claim = %+v, %v; want ownership lost", command, err)
	}
	assertMatchingCommandUnchanged(t, db, commandID)
	if err := db.Where("partition_id = ?", claim.PartitionID).Delete(&repository.PartitionOwnership{}).Error; err != nil {
		t.Fatalf("delete partition ownership: %v", err)
	}
	if command, err := commandRepo.ClaimNext(ctx, claim.PartitionID, claim.OwnerID, claim.FencingToken, time.Minute); command != nil || !errors.Is(err, repository.ErrMatchingCommandPartitionOwnershipLost) {
		t.Fatalf("missing partition claim = %+v, %v; want ownership lost", command, err)
	}
	assertMatchingCommandUnchanged(t, db, commandID)
}

func TestMatchingCommandPostgresPartitionTakeoverRacesClaim(t *testing.T) {
	db := openTradingTestDatabase(t)
	commandRepo := repository.NewMatchingCommandRepository(db)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	claim := acquireMatchingCommandPartition(t, db, "INFY", 500*time.Millisecond)
	orderIDs := make([]uuid.UUID, 0, 1)
	t.Cleanup(func() { cleanupMatchingCommandFixtures(t, db, orderIDs) })
	commandID := createMatchingCommandFixture(t, db, &orderIDs, "partition-takeover-race")

	locked := make(chan struct{})
	releaseLock := make(chan struct{})
	lockResult := make(chan error, 1)
	go func() {
		lockResult <- db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var ownership repository.PartitionOwnership
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				First(&ownership, "partition_id = ?", claim.PartitionID).Error; err != nil {
				return err
			}
			close(locked)
			<-releaseLock
			return nil
		})
	}()
	select {
	case <-locked:
	case <-ctx.Done():
		t.Fatal("could not lock partition ownership fixture")
	}
	time.Sleep(600 * time.Millisecond)

	newOwner := "matching-command-takeover-" + uuid.NewString()
	takeoverResult := make(chan error, 1)
	go func() {
		_, err := repository.NewPartitionOwnershipRepository(db).
			AcquirePartition(ctx, claim.PartitionID, newOwner, time.Minute)
		takeoverResult <- err
	}()
	claimResult := make(chan error, 1)
	go func() {
		command, err := commandRepo.ClaimNext(ctx, claim.PartitionID, claim.OwnerID, claim.FencingToken, time.Minute)
		if err == nil && command != nil {
			claimResult <- errors.New("stale partition owner claimed a command")
			return
		}
		claimResult <- err
	}()
	time.Sleep(50 * time.Millisecond)
	close(releaseLock)
	if err := <-lockResult; err != nil {
		t.Fatalf("release held ownership transaction: %v", err)
	}
	if err := <-takeoverResult; err != nil {
		t.Fatalf("take over expired partition: %v", err)
	}
	if err := <-claimResult; !errors.Is(err, repository.ErrMatchingCommandPartitionOwnershipLost) {
		t.Fatalf("stale claim during takeover = %v, want ownership lost", err)
	}
	assertMatchingCommandUnchanged(t, db, commandID)
}

func createMatchingCommandFixture(t *testing.T, db *gorm.DB, orderIDs *[]uuid.UUID, key string) uuid.UUID {
	return createMatchingCommandFixtureForSymbol(t, db, orderIDs, key, "INFY")
}

func createMatchingCommandFixtureForSymbol(t *testing.T, db *gorm.DB, orderIDs *[]uuid.UUID, key, symbol string) uuid.UUID {
	t.Helper()
	orderID, userID := uuid.New(), uuid.New()
	price := int64(100)
	fixtureTime := time.Date(1, time.January, 1, 0, 0, 0, 0, time.UTC)
	acceptedAt := time.Now().UTC()
	order := repository.Order{
		ID: orderID, UserID: userID, IdempotencyKey: "matching-command-claim-fixture-" + key + "-" + uuid.NewString(),
		RequestHash: "matching-command-claim-test", Symbol: symbol, Side: repository.OrderSideBuy,
		Type: repository.OrderTypeLimit, TimeInForce: repository.TimeInForceGTC, Status: repository.OrderStatusOpen,
		Quantity: 1, LimitPricePaise: &price, ReservedCashPaise: 100, AcceptedAt: &acceptedAt, Version: 3,
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create matching command order fixture: %v", err)
	}
	partitionID, err := partition.NewDefaultMapper().PartitionID(order.Symbol)
	if err != nil {
		t.Fatalf("map matching command fixture symbol: %v", err)
	}
	command := repository.MatchingCommand{
		ID: uuid.New(), OrderID: orderID, Symbol: order.Symbol, PartitionID: partitionID,
		Status:      repository.MatchingCommandPending,
		AvailableAt: fixtureTime, CreatedAt: fixtureTime, UpdatedAt: fixtureTime,
	}
	if err := db.Create(&command).Error; err != nil {
		t.Fatalf("create matching command fixture: %v", err)
	}
	*orderIDs = append(*orderIDs, orderID)
	return command.ID
}

func acquireMatchingCommandPartition(
	t *testing.T,
	db *gorm.DB,
	symbol string,
	lease time.Duration,
) domain.ExecutionPartitionClaim {
	t.Helper()
	partitionID, err := partition.NewDefaultMapper().PartitionID(symbol)
	if err != nil {
		t.Fatalf("map test symbol %q: %v", symbol, err)
	}
	ownerID := "matching-command-test-" + uuid.NewString()
	ownership, err := repository.NewPartitionOwnershipRepository(db).
		AcquirePartition(context.Background(), partitionID, ownerID, lease)
	if err != nil {
		t.Fatalf("acquire test partition %d: %v", partitionID, err)
	}
	t.Cleanup(func() {
		if err := db.Where("partition_id = ?", partitionID).Delete(&repository.PartitionOwnership{}).Error; err != nil {
			t.Errorf("clean matching command partition ownership: %v", err)
		}
	})
	return domain.ExecutionPartitionClaim{PartitionID: partitionID, OwnerID: ownerID, FencingToken: ownership.FencingToken}
}

func symbolsForDifferentPartitions(t *testing.T) (string, string) {
	t.Helper()
	mapper := partition.NewDefaultMapper()
	firstSymbol, firstID := "", -1
	for _, symbol := range []string{"INFY", "TCS", "RELIANCE", "HDFCBANK", "ICICIBANK", "SBIN", "ITC", "WIPRO", "BHARTIARTL", "LT"} {
		id, err := mapper.PartitionID(symbol)
		if err != nil {
			t.Fatal(err)
		}
		if firstID == -1 {
			firstSymbol, firstID = symbol, id
			continue
		}
		if id != firstID {
			return firstSymbol, symbol
		}
	}
	t.Fatal("test symbols did not map to two distinct partitions")
	return "", ""
}

func cleanupMatchingCommandFixtures(t *testing.T, db *gorm.DB, orderIDs []uuid.UUID) {
	t.Helper()
	if len(orderIDs) == 0 {
		return
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("order_id IN ?", orderIDs).Delete(&repository.MatchingCommand{}).Error; err != nil {
			return err
		}
		return tx.Where("id IN ?", orderIDs).Delete(&repository.Order{}).Error
	}); err != nil {
		t.Errorf("clean matching command fixtures: %v", err)
	}
}

func assertMatchingCommandUnchanged(t *testing.T, db *gorm.DB, commandID uuid.UUID) {
	t.Helper()
	var command repository.MatchingCommand
	if err := db.First(&command, "id = ?", commandID).Error; err != nil {
		t.Fatalf("load command after rejected claim: %v", err)
	}
	if command.Status != repository.MatchingCommandPending || command.Attempts != 0 || command.ClaimToken != nil || command.ClaimedAt != nil || command.LockedUntil != nil {
		t.Fatalf("rejected claim modified command: %+v", command)
	}
}

func cleanupPreviousMatchingCommandClaimFixtures(t *testing.T, db *gorm.DB) {
	t.Helper()
	const prefix = "matching-command-claim-fixture-%"
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`DELETE FROM matching_commands
			WHERE order_id IN (SELECT id FROM orders WHERE idempotency_key LIKE ?)`, prefix).Error; err != nil {
			return err
		}
		return tx.Where("idempotency_key LIKE ?", prefix).Delete(&repository.Order{}).Error
	}); err != nil {
		t.Fatalf("clean previous matching command claim fixtures: %v", err)
	}
}

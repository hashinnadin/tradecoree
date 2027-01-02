package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	repository "github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/domain/matching/partition"
	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
	"gorm.io/gorm"
)

func TestPortfolioOperationPostgresReservationCancellationExpiryAndLateSuccess(t *testing.T) {
	db := openTradingTestDatabase(t)
	var migrationV5Applied bool
	if err := db.Raw("SELECT EXISTS (SELECT 1 FROM trading_schema_migrations WHERE version = 5)").Scan(&migrationV5Applied).Error; err != nil {
		t.Fatalf("verify Trading migration v5 record: %v", err)
	}
	if !migrationV5Applied {
		t.Fatal("Trading migration v5 was not applied")
	}
	orders := repository.NewOrderRepository(db)
	operations := repository.NewPortfolioOperationRepository(db)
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
			if err := tx.Where("order_id IN ?", orderIDs).Delete(&repository.PortfolioOperation{}).Error; err != nil {
				return err
			}
			if err := tx.Where("order_id IN ?", orderIDs).Delete(&repository.WalletOperation{}).Error; err != nil {
				return err
			}
			return tx.Where("id IN ?", orderIDs).Delete(&repository.Order{}).Error
		}); err != nil {
			t.Errorf("clean up Portfolio operation fixtures: %v", err)
		}
	})

	create := func(key string, tif repository.TimeInForce, expireAt *time.Time) *domain.Order {
		t.Helper()
		price := int64(1000)
		order, err := orderService.CreateOrder(ctx, service.CreateOrderRequest{UserID: userID, IdempotencyKey: key, Symbol: "INFY", Side: repository.OrderSideSell, Type: repository.OrderTypeLimit, Quantity: 5, LimitPricePaise: &price, TimeInForce: tif, ExpireAt: expireAt})
		if err != nil {
			t.Fatalf("create LIMIT SELL order: %v", err)
		}
		orderIDs = append(orderIDs, order.ID)
		if order.Status != repository.OrderStatusPending || order.ReservedQuantity != 0 {
			t.Fatalf("new order state = %s/%d", order.Status, order.ReservedQuantity)
		}
		return order
	}

	unclaimed := create("portfolio-cancel-before-"+uuid.NewString(), repository.TimeInForceGTC, nil)
	if repeated, err := orderService.CreateOrder(ctx, service.CreateOrderRequest{UserID: userID, IdempotencyKey: unclaimed.IdempotencyKey, Symbol: unclaimed.Symbol, Side: unclaimed.Side, Type: unclaimed.Type, Quantity: unclaimed.Quantity, LimitPricePaise: unclaimed.LimitPricePaise}); err != nil || repeated.ID != unclaimed.ID {
		t.Fatalf("duplicate LIMIT SELL request = %+v, %v", repeated, err)
	}
	if cancelled, err := orderService.CancelOrder(ctx, userID, unclaimed.ID); err != nil || cancelled.Status != repository.OrderStatusCancelled {
		t.Fatalf("cancel before reservation = %+v, %v", cancelled, err)
	}
	var unclaimedReserve repository.PortfolioOperation
	if err := db.Where("order_id = ? AND operation_type = ?", unclaimed.ID, repository.PortfolioOperationReserve).First(&unclaimedReserve).Error; err != nil {
		t.Fatalf("load unclaimed reserve: %v", err)
	}
	if unclaimedReserve.Status != repository.PortfolioOperationCancelled {
		t.Fatalf("unclaimed reserve status = %s", unclaimedReserve.Status)
	}
	var opCount int64
	if err := db.Model(&repository.PortfolioOperation{}).Where("order_id = ?", unclaimed.ID).Count(&opCount).Error; err != nil || opCount != 1 {
		t.Fatalf("duplicate request operation count = %d, err %v", opCount, err)
	}

	failureOrder := create("portfolio-failed-reserve-"+uuid.NewString(), repository.TimeInForceGTC, nil)
	failureClaim, err := operations.ClaimNext(ctx, time.Minute)
	if err != nil || failureClaim == nil || failureClaim.OrderID != failureOrder.ID {
		t.Fatalf("claim failed Portfolio reservation = %+v, %v", failureClaim, err)
	}
	if err := operations.FailReservation(ctx, failureClaim, "INSUFFICIENT_SHARES", "INSUFFICIENT_SHARES"); err != nil {
		t.Fatalf("record failed Portfolio reservation: %v", err)
	}
	failedOrder, err := orders.GetOrderByID(ctx, failureOrder.ID)
	if err != nil || failedOrder.Status != repository.OrderStatusRejected || failedOrder.AcceptedAt != nil || failedOrder.ReservedQuantity != 0 {
		t.Fatalf("failed Portfolio reservation activated or reserved shares: %+v, %v", failedOrder, err)
	}

	cancelRace := create("portfolio-cancel-race-"+uuid.NewString(), repository.TimeInForceGTC, nil)
	cancelClaim, err := operations.ClaimNext(ctx, time.Minute)
	if err != nil || cancelClaim == nil || cancelClaim.OrderID != cancelRace.ID {
		t.Fatalf("claim cancellation race reservation = %+v, %v", cancelClaim, err)
	}
	if cancelled, err := orderService.CancelOrder(ctx, userID, cancelRace.ID); err != nil || cancelled.Status != repository.OrderStatusCancelled {
		t.Fatalf("cancel in-flight reservation = %+v, %v", cancelled, err)
	}
	if err := operations.CompleteReservation(ctx, cancelClaim); err != nil {
		t.Fatalf("complete late reservation after cancellation: %v", err)
	}
	if err := operations.CompleteReservation(ctx, cancelClaim); err != nil {
		t.Fatalf("idempotent late Portfolio reservation retry: %v", err)
	}
	release := repository.PortfolioOperation{}
	if err := db.Where("order_id = ? AND operation_type = ?", cancelRace.ID, repository.PortfolioOperationRelease).First(&release).Error; err != nil {
		t.Fatalf("load cancellation compensation: %v", err)
	}
	if release.Status != repository.PortfolioOperationPending || release.Quantity != cancelRace.Quantity {
		t.Fatalf("cancellation compensation = %+v", release)
	}
	if err := db.Model(&repository.PortfolioOperation{}).Where("id = ?", release.ID).Update("status", repository.PortfolioOperationSucceeded).Error; err != nil {
		t.Fatalf("complete fixture cancellation compensation: %v", err)
	}

	first := create("portfolio-cancel-"+uuid.NewString(), repository.TimeInForceGTC, nil)
	claimed, err := operations.ClaimNext(ctx, time.Minute)
	if err != nil || claimed == nil || claimed.OrderID != first.ID {
		t.Fatalf("claim reservation = %+v, %v", claimed, err)
	}
	if err := operations.CompleteReservation(ctx, claimed); err != nil {
		t.Fatalf("complete reservation: %v", err)
	}
	if err := operations.CompleteReservation(ctx, claimed); err != nil {
		t.Fatalf("idempotent duplicate Portfolio completion: %v", err)
	}
	stored, err := orders.GetOrderByID(ctx, first.ID)
	if err != nil || stored.Status != repository.OrderStatusOpen || stored.ReservedQuantity != first.Quantity || stored.AcceptedAt == nil || stored.Version != first.Version+2 {
		t.Fatalf("activated order = %+v, err=%v", stored, err)
	}
	var matchingCommand repository.MatchingCommand
	if err := db.Where("order_id = ?", first.ID).First(&matchingCommand).Error; err != nil || matchingCommand.Status != repository.MatchingCommandPending || matchingCommand.Symbol != first.Symbol {
		t.Fatalf("SELL matching command = %+v, err=%v", matchingCommand, err)
	}
	wantPartitionID, err := partition.NewDefaultMapper().PartitionID(first.Symbol)
	if err != nil {
		t.Fatal(err)
	}
	if matchingCommand.PartitionID != wantPartitionID {
		t.Fatalf("SELL matching command partition ID = %d, want %d", matchingCommand.PartitionID, wantPartitionID)
	}
	var matchingCommandCount int64
	if err := db.Model(&repository.MatchingCommand{}).Where("order_id = ?", first.ID).Count(&matchingCommandCount).Error; err != nil || matchingCommandCount != 1 {
		t.Fatalf("SELL matching command count after duplicate completion = %d, err=%v", matchingCommandCount, err)
	}
	if updated, err := orders.CancelOrderIfVersion(ctx, userID, first.ID, stored.Version); err != nil || !updated {
		t.Fatalf("cancel reserved order = %t, %v", updated, err)
	}
	release = repository.PortfolioOperation{}
	if err := db.Where("order_id = ? AND operation_type = ?", first.ID, repository.PortfolioOperationRelease).First(&release).Error; err != nil {
		t.Fatalf("load cancellation release: %v", err)
	}
	if release.Status != repository.PortfolioOperationPending || release.Quantity != first.Quantity {
		t.Fatalf("release operation = %+v", release)
	}
	if err := db.Model(&repository.PortfolioOperation{}).Where("id = ?", release.ID).Update("status", repository.PortfolioOperationSucceeded).Error; err != nil {
		t.Fatalf("complete fixture release: %v", err)
	}

	future := time.Now().UTC().Add(time.Hour)
	second := create("portfolio-late-expiry-"+uuid.NewString(), repository.TimeInForceGTD, &future)
	claim, err := operations.ClaimNext(ctx, time.Minute)
	if err != nil || claim == nil || claim.OrderID != second.ID {
		t.Fatalf("claim second reservation = %+v, %v", claim, err)
	}
	past := time.Now().UTC().Add(-time.Second)
	if err := db.Model(&repository.Order{}).Where("id = ?", second.ID).Update("expire_at", past).Error; err != nil {
		t.Fatalf("expire fixture: %v", err)
	}
	candidates, err := orders.GetExpiredOrders(ctx, time.Now().UTC(), 10)
	if err != nil {
		t.Fatalf("find expired order: %v", err)
	}
	found := false
	for _, candidate := range candidates {
		if candidate.ID == second.ID {
			found = true
			if updated, expireErr := orders.ExpireOrderIfVersion(ctx, candidate.ID, candidate.Version, candidate.Status, time.Now().UTC()); expireErr != nil || !updated {
				t.Fatalf("expire order = %t, %v", updated, expireErr)
			}
		}
	}
	if !found {
		t.Fatal("pending GTD order not found by expiry worker query")
	}
	if err := operations.CompleteReservation(ctx, claim); err != nil {
		t.Fatalf("complete late reservation: %v", err)
	}
	stored, err = orders.GetOrderByID(ctx, second.ID)
	if err != nil || stored.Status != repository.OrderStatusExpired || stored.ReservedQuantity != second.Quantity {
		t.Fatalf("late reservation order = %+v, err=%v", stored, err)
	}
	release = repository.PortfolioOperation{}
	if err := db.Where("order_id = ? AND operation_type = ?", second.ID, repository.PortfolioOperationRelease).First(&release).Error; err != nil {
		t.Fatalf("load compensating release: %v", err)
	}
	if release.Status != repository.PortfolioOperationPending || release.Quantity != second.Quantity {
		t.Fatalf("compensating release = %+v", release)
	}
	if err := db.Model(&repository.PortfolioOperation{}).Where("id = ?", release.ID).Update("status", repository.PortfolioOperationSucceeded).Error; err != nil {
		t.Fatalf("complete fixture compensation: %v", err)
	}

	future = time.Now().UTC().Add(time.Hour)
	third := create("portfolio-expiry-after-reserve-"+uuid.NewString(), repository.TimeInForceGTD, &future)
	thirdClaim, err := operations.ClaimNext(ctx, time.Minute)
	if err != nil || thirdClaim == nil || thirdClaim.OrderID != third.ID {
		t.Fatalf("claim third reservation = %+v, %v", thirdClaim, err)
	}
	if err := operations.CompleteReservation(ctx, thirdClaim); err != nil {
		t.Fatalf("complete third reservation: %v", err)
	}
	thirdStored, err := orders.GetOrderByID(ctx, third.ID)
	if err != nil || thirdStored.Status != repository.OrderStatusOpen || thirdStored.AcceptedAt == nil {
		t.Fatalf("third order = %+v, %v", thirdStored, err)
	}
	thirdMatchingCommand := repository.MatchingCommand{}
	if err := db.Where("order_id = ?", third.ID).First(&thirdMatchingCommand).Error; err != nil || thirdMatchingCommand.OrderID != third.ID || thirdMatchingCommand.Status != repository.MatchingCommandPending {
		t.Fatalf("expired-later SELL matching command = %+v, err=%v", thirdMatchingCommand, err)
	}
	thirdPartitionID, err := partition.NewDefaultMapper().PartitionID(third.Symbol)
	if err != nil {
		t.Fatal(err)
	}
	if thirdMatchingCommand.PartitionID != thirdPartitionID {
		t.Fatalf("third SELL matching command partition ID = %d, want %d", thirdMatchingCommand.PartitionID, thirdPartitionID)
	}
	if err := db.Model(&repository.Order{}).Where("id = ?", third.ID).Update("expire_at", past).Error; err != nil {
		t.Fatalf("expire reserved fixture: %v", err)
	}
	candidates, err = orders.GetExpiredOrders(ctx, time.Now().UTC(), 10)
	if err != nil {
		t.Fatalf("find reserved expired order: %v", err)
	}
	found = false
	for _, candidate := range candidates {
		if candidate.ID == third.ID {
			found = true
			if updated, expireErr := orders.ExpireOrderIfVersion(ctx, candidate.ID, candidate.Version, candidate.Status, time.Now().UTC()); expireErr != nil || !updated {
				t.Fatalf("expire reserved order = %t, %v", updated, expireErr)
			}
		}
	}
	if !found {
		t.Fatal("reserved GTD order was not found by expiry worker query")
	}
	release = repository.PortfolioOperation{}
	if err := db.Where("order_id = ? AND operation_type = ?", third.ID, repository.PortfolioOperationRelease).First(&release).Error; err != nil {
		t.Fatalf("load post-reservation expiry release: %v", err)
	}
	if release.Status != repository.PortfolioOperationPending || release.Quantity != third.Quantity {
		t.Fatalf("post-reservation expiry release = %+v", release)
	}
}

func TestTradingPostgresLimitBuyWalletReservationRemainsIntact(t *testing.T) {
	db := openTradingTestDatabase(t)
	repo := repository.NewOrderRepository(db)
	orders := service.NewOrderService(repository.NewOrderPortAdapter(repo))
	ctx := context.Background()
	userID := uuid.New()
	price := int64(2500)
	order, err := orders.CreateOrder(ctx, service.CreateOrderRequest{UserID: userID, IdempotencyKey: "wallet-regression-" + uuid.NewString(), Symbol: "INFY", Side: repository.OrderSideBuy, Type: repository.OrderTypeLimit, Quantity: 4, LimitPricePaise: &price})
	if err != nil {
		t.Fatalf("create LIMIT BUY: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("order_id = ?", order.ID).Delete(&repository.WalletOperation{}).Error; err != nil {
				return err
			}
			return tx.Delete(&repository.Order{}, "id = ?", order.ID).Error
		}); err != nil {
			t.Errorf("clean up LIMIT BUY fixture: %v", err)
		}
	})
	var operation repository.WalletOperation
	if err := db.Where("order_id = ? AND operation_type = ?", order.ID, repository.WalletOperationReserve).First(&operation).Error; err != nil {
		t.Fatalf("load Wallet reservation intent: %v", err)
	}
	if order.Status != repository.OrderStatusPending || order.ReservedCashPaise != 0 || operation.AmountPaise != price*order.Quantity || operation.Status != repository.WalletOperationPending {
		t.Fatalf("LIMIT BUY order/operation = %+v / %+v", order, operation)
	}
}

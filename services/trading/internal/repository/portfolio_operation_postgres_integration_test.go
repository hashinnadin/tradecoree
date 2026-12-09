package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
	"gorm.io/gorm"
)

func TestPortfolioOperationPostgresReservationCancellationExpiryAndLateSuccess(t *testing.T) {
	db := openTradingTestDatabase(t)
	orders := repository.NewOrderRepository(db)
	operations := repository.NewPortfolioOperationRepository(db)
	orderService := service.NewOrderService(orders)
	ctx := context.Background()
	userID := uuid.New()
	orderIDs := make([]uuid.UUID, 0, 2)
	t.Cleanup(func() {
		if len(orderIDs) == 0 {
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("order_id IN ?", orderIDs).Delete(&model.PortfolioOperation{}).Error; err != nil {
				return err
			}
			if err := tx.Where("order_id IN ?", orderIDs).Delete(&model.WalletOperation{}).Error; err != nil {
				return err
			}
			return tx.Where("id IN ?", orderIDs).Delete(&model.Order{}).Error
		}); err != nil {
			t.Errorf("clean up Portfolio operation fixtures: %v", err)
		}
	})

	create := func(key string, tif model.TimeInForce, expireAt *time.Time) *model.Order {
		t.Helper()
		price := int64(1000)
		order, err := orderService.CreateOrder(ctx, service.CreateOrderRequest{UserID: userID, IdempotencyKey: key, Symbol: "INFY", Side: model.OrderSideSell, Type: model.OrderTypeLimit, Quantity: 5, LimitPricePaise: &price, TimeInForce: tif, ExpireAt: expireAt})
		if err != nil {
			t.Fatalf("create LIMIT SELL order: %v", err)
		}
		orderIDs = append(orderIDs, order.ID)
		if order.Status != model.OrderStatusPending || order.ReservedQuantity != 0 {
			t.Fatalf("new order state = %s/%d", order.Status, order.ReservedQuantity)
		}
		return order
	}

	first := create("portfolio-cancel-"+uuid.NewString(), model.TimeInForceGTC, nil)
	claimed, err := operations.ClaimNext(ctx, time.Minute)
	if err != nil || claimed == nil || claimed.OrderID != first.ID {
		t.Fatalf("claim reservation = %+v, %v", claimed, err)
	}
	if err := operations.CompleteReservation(ctx, claimed); err != nil {
		t.Fatalf("complete reservation: %v", err)
	}
	stored, err := orders.GetOrderByID(ctx, first.ID)
	if err != nil || stored.Status != model.OrderStatusReserved || stored.ReservedQuantity != first.Quantity {
		t.Fatalf("reserved order = %+v, err=%v", stored, err)
	}
	if updated, err := orders.CancelOrderIfVersion(ctx, userID, first.ID, stored.Version); err != nil || !updated {
		t.Fatalf("cancel reserved order = %t, %v", updated, err)
	}
	var release model.PortfolioOperation
	if err := db.Where("order_id = ? AND operation_type = ?", first.ID, model.PortfolioOperationRelease).First(&release).Error; err != nil {
		t.Fatalf("load cancellation release: %v", err)
	}
	if release.Status != model.PortfolioOperationPending || release.Quantity != first.Quantity {
		t.Fatalf("release operation = %+v", release)
	}
	if err := db.Model(&model.PortfolioOperation{}).Where("id = ?", release.ID).Update("status", model.PortfolioOperationSucceeded).Error; err != nil {
		t.Fatalf("complete fixture release: %v", err)
	}

	future := time.Now().UTC().Add(time.Hour)
	second := create("portfolio-late-expiry-"+uuid.NewString(), model.TimeInForceGTD, &future)
	claim, err := operations.ClaimNext(ctx, time.Minute)
	if err != nil || claim == nil || claim.OrderID != second.ID {
		t.Fatalf("claim second reservation = %+v, %v", claim, err)
	}
	past := time.Now().UTC().Add(-time.Second)
	if err := db.Model(&model.Order{}).Where("id = ?", second.ID).Update("expire_at", past).Error; err != nil {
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
	if err != nil || stored.Status != model.OrderStatusExpired || stored.ReservedQuantity != second.Quantity {
		t.Fatalf("late reservation order = %+v, err=%v", stored, err)
	}
	if err := db.Where("order_id = ? AND operation_type = ?", second.ID, model.PortfolioOperationRelease).First(&release).Error; err != nil {
		t.Fatalf("load compensating release: %v", err)
	}
	if release.Status != model.PortfolioOperationPending || release.Quantity != second.Quantity {
		t.Fatalf("compensating release = %+v", release)
	}
}

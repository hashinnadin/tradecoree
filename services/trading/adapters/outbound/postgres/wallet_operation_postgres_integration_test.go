package postgres_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	repository "github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/postgres"
	"gorm.io/gorm"
)

func TestWalletOperationPostgresClaimAndLateReservationCompensation(t *testing.T) {
	db := openTradingTestDatabase(t)
	orderRepo := repository.NewOrderRepository(db)
	opRepo := repository.NewWalletOperationRepository(db)
	ctx := context.Background()
	userID := uuid.New()
	orderIDs := []uuid.UUID{}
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
			t.Errorf("clean up wallet operation fixtures: %v", err)
		}
	})

	makeOrderAndOperation := func(key string, amount int64) (*repository.Order, *repository.WalletOperation) {
		t.Helper()
		order := &repository.Order{
			ID: uuid.New(), UserID: userID, IdempotencyKey: key, RequestHash: "wallet-operation-test-hash",
			Symbol: "INFY", Side: repository.OrderSideBuy, Type: repository.OrderTypeLimit,
			TimeInForce: repository.TimeInForceGTC, Status: repository.OrderStatusPending,
			Quantity: 2, LimitPricePaise: int64Ptr(amount / 2), Version: 1,
		}
		operation := &repository.WalletOperation{
			ID: uuid.New(), OrderID: order.ID, UserID: userID, Type: repository.WalletOperationReserve,
			Status: repository.WalletOperationPending, AmountPaise: amount,
			IdempotencyKey: "order:" + order.ID.String() + ":reserve", AvailableAt: time.Now().UTC(),
		}
		if err := orderRepo.CreateOrderWithWalletOperation(ctx, order, operation); err != nil {
			t.Fatalf("create order and reservation intent: %v", err)
		}
		orderIDs = append(orderIDs, order.ID)
		return order, operation
	}

	firstOrder, _ := makeOrderAndOperation("wallet-claim-"+uuid.NewString(), 1000)
	var wg sync.WaitGroup
	var mu sync.Mutex
	claimed := 0
	var winner *repository.WalletOperation
	claimErrors := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			operation, err := opRepo.ClaimNext(ctx, 30*time.Second)
			if err != nil {
				claimErrors <- err
				return
			}
			if operation != nil && operation.OrderID == firstOrder.ID {
				mu.Lock()
				claimed++
				winner = operation
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	close(claimErrors)
	for err := range claimErrors {
		t.Fatalf("claim operation: %v", err)
	}
	if claimed != 1 {
		t.Fatalf("concurrent claims for one operation = %d, want exactly one", claimed)
	}
	if err := opRepo.CompleteReservation(ctx, winner); err != nil {
		t.Fatalf("complete normal reservation: %v", err)
	}
	var reserved repository.Order
	if err := db.First(&reserved, "id = ?", firstOrder.ID).Error; err != nil {
		t.Fatal(err)
	}
	if reserved.Status != repository.OrderStatusOpen || reserved.ReservedCashPaise != 1000 || reserved.Version != 3 || reserved.AcceptedAt == nil {
		t.Fatalf("order after successful reservation = status %s, reserved %d, version %d, accepted_at %v", reserved.Status, reserved.ReservedCashPaise, reserved.Version, reserved.AcceptedAt)
	}
	if err := opRepo.CompleteReservation(ctx, winner); err != nil {
		t.Fatalf("idempotent duplicate completion: %v", err)
	}
	var duplicateChecked repository.Order
	if err := db.First(&duplicateChecked, "id = ?", firstOrder.ID).Error; err != nil {
		t.Fatal(err)
	}
	if duplicateChecked.Status != repository.OrderStatusOpen || duplicateChecked.Version != 3 {
		t.Fatalf("duplicate completion changed activated order: status %s, version %d", duplicateChecked.Status, duplicateChecked.Version)
	}
	firstClaim, err := opRepo.ClaimNext(ctx, 30*time.Second)
	if err != nil || firstClaim != nil {
		t.Fatalf("second claim of leased operation = %+v, %v; want no operation", firstClaim, err)
	}
	cancelledAfterActivation, err := orderRepo.CancelOrderIfVersion(ctx, userID, firstOrder.ID, reserved.Version)
	if err != nil || !cancelledAfterActivation {
		t.Fatalf("cancel activated LIMIT BUY = %t, %v", cancelledAfterActivation, err)
	}
	releaseClaim, err := opRepo.ClaimNext(ctx, 30*time.Second)
	if err != nil || releaseClaim == nil || releaseClaim.Type != repository.WalletOperationRelease || releaseClaim.OrderID != firstOrder.ID {
		t.Fatalf("claim release after activated-order cancellation = %+v, %v", releaseClaim, err)
	}
	if err := opRepo.CompleteRelease(ctx, releaseClaim); err != nil {
		t.Fatalf("complete release after activated-order cancellation: %v", err)
	}
	if err := db.First(&reserved, "id = ?", firstOrder.ID).Error; err != nil {
		t.Fatal(err)
	}
	if reserved.Status != repository.OrderStatusCancelled || reserved.ReservedCashPaise != 0 {
		t.Fatalf("order after release following activation = status %s, reserved %d", reserved.Status, reserved.ReservedCashPaise)
	}
	failureOrder, _ := makeOrderAndOperation("wallet-failed-reserve-"+uuid.NewString(), 3000)
	failureClaim, err := opRepo.ClaimNext(ctx, 30*time.Second)
	if err != nil || failureClaim == nil || failureClaim.OrderID != failureOrder.ID {
		t.Fatalf("claim failed reservation fixture = %+v, %v", failureClaim, err)
	}
	if err := opRepo.FailReservation(ctx, failureClaim, "INSUFFICIENT_FUNDS", "INSUFFICIENT_FUNDS"); err != nil {
		t.Fatalf("record failed reservation: %v", err)
	}
	failedOrder := repository.Order{}
	if err := db.First(&failedOrder, "id = ?", failureOrder.ID).Error; err != nil {
		t.Fatal(err)
	}
	if failedOrder.Status != repository.OrderStatusRejected || failedOrder.AcceptedAt != nil || failedOrder.ReservedCashPaise != 0 {
		t.Fatalf("failed Wallet reservation activated or reserved funds: %+v", failedOrder)
	}

	secondOrder, _ := makeOrderAndOperation("wallet-late-reserve-"+uuid.NewString(), 2000)
	claimedOperation, err := opRepo.ClaimNext(ctx, 30*time.Second)
	if err != nil || claimedOperation == nil || claimedOperation.OrderID != secondOrder.ID {
		t.Fatalf("claim second operation = %+v, %v", claimedOperation, err)
	}
	updated, err := orderRepo.CancelOrderIfVersion(ctx, userID, secondOrder.ID, secondOrder.Version)
	if err != nil || !updated {
		t.Fatalf("cancel while Wallet RPC is in flight = updated %v, err %v", updated, err)
	}
	if err := opRepo.CompleteReservation(ctx, claimedOperation); err != nil {
		t.Fatalf("complete late successful reservation: %v", err)
	}
	if err := opRepo.CompleteReservation(ctx, claimedOperation); err != nil {
		t.Fatalf("idempotent late-reservation retry: %v", err)
	}
	var cancelled repository.Order
	if err := db.First(&cancelled, "id = ?", secondOrder.ID).Error; err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != repository.OrderStatusCancelled || cancelled.ReservedCashPaise != 2000 {
		t.Fatalf("order after late reservation = status %s, reserved %d", cancelled.Status, cancelled.ReservedCashPaise)
	}
	var release repository.WalletOperation
	if err := db.Where("order_id = ? AND operation_type = ?", secondOrder.ID, repository.WalletOperationRelease).First(&release).Error; err != nil {
		t.Fatalf("load compensating release: %v", err)
	}
	if release.Status != repository.WalletOperationPending || release.AmountPaise != 2000 {
		t.Fatalf("compensating release = %+v", release)
	}
	releaseClaim, err = opRepo.ClaimNext(ctx, 30*time.Second)
	if err != nil || releaseClaim == nil || releaseClaim.Type != repository.WalletOperationRelease {
		t.Fatalf("claim compensating release = %+v, %v", releaseClaim, err)
	}
	if err := opRepo.CompleteRelease(ctx, releaseClaim); err != nil {
		t.Fatalf("complete compensating release: %v", err)
	}
	if err := db.First(&cancelled, "id = ?", secondOrder.ID).Error; err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != repository.OrderStatusCancelled || cancelled.ReservedCashPaise != 0 {
		t.Fatalf("order after release = status %s, reserved %d", cancelled.Status, cancelled.ReservedCashPaise)
	}

	expiredAt := time.Now().UTC().Add(-time.Minute)
	expiredOrder := &repository.Order{
		ID: uuid.New(), UserID: userID, IdempotencyKey: "wallet-late-expiry-" + uuid.NewString(),
		RequestHash: "wallet-operation-test-hash", Symbol: "INFY", Side: repository.OrderSideBuy,
		Type: repository.OrderTypeLimit, TimeInForce: repository.TimeInForceGTD, ExpireAt: &expiredAt,
		Status: repository.OrderStatusPending, Quantity: 2, LimitPricePaise: int64Ptr(1000), Version: 1,
	}
	expiredOperation := &repository.WalletOperation{
		ID: uuid.New(), OrderID: expiredOrder.ID, UserID: userID, Type: repository.WalletOperationReserve,
		Status: repository.WalletOperationPending, AmountPaise: 2000,
		IdempotencyKey: "order:" + expiredOrder.ID.String() + ":reserve", AvailableAt: time.Now().UTC(),
	}
	if err := orderRepo.CreateOrderWithWalletOperation(ctx, expiredOrder, expiredOperation); err != nil {
		t.Fatalf("create expiring order and reservation: %v", err)
	}
	orderIDs = append(orderIDs, expiredOrder.ID)
	expiredClaim, err := opRepo.ClaimNext(ctx, 30*time.Second)
	if err != nil || expiredClaim == nil || expiredClaim.OrderID != expiredOrder.ID {
		t.Fatalf("claim expiring reservation = %+v, %v", expiredClaim, err)
	}
	updated, err = orderRepo.ExpireOrderIfVersion(ctx, expiredOrder.ID, expiredOrder.Version, repository.OrderStatusPending, time.Now())
	if err != nil || !updated {
		t.Fatalf("expire while Wallet RPC is in flight = updated %v, err %v", updated, err)
	}
	if err := opRepo.CompleteReservation(ctx, expiredClaim); err != nil {
		t.Fatalf("complete reservation after order expiry: %v", err)
	}
	cancelled = repository.Order{}
	if err := db.First(&cancelled, "id = ?", expiredOrder.ID).Error; err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != repository.OrderStatusExpired || cancelled.ReservedCashPaise != 2000 {
		t.Fatalf("order after late reservation/expiry = status %s, reserved %d", cancelled.Status, cancelled.ReservedCashPaise)
	}
	release = repository.WalletOperation{}
	if err := db.Where("order_id = ? AND operation_type = ? AND status = ?", expiredOrder.ID,
		repository.WalletOperationRelease, repository.WalletOperationPending).First(&release).Error; err != nil {
		t.Fatalf("load expiry compensation: %v", err)
	}
}

func int64Ptr(value int64) *int64 { return &value }

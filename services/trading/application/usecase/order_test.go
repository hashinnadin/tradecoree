package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

type orderRepositoryFake struct {
	byKey              *domain.Order
	created            *domain.Order
	walletOperation    *domain.WalletOperation
	portfolioOperation *domain.PortfolioOperation
	getErr             error
	createErr          error
	recoveryErr        error
	historyFilter      out.OrderHistoryFilter
	history            []domain.Order
}

func (f *orderRepositoryFake) CreateOrder(_ context.Context, order *domain.Order) error {
	f.created = order
	if f.createErr == nil {
		f.byKey = order
	}
	return f.createErr
}
func (f *orderRepositoryFake) CreateOrderWithWalletOperation(_ context.Context, order *domain.Order, operation *domain.WalletOperation) error {
	f.created, f.walletOperation = order, operation
	if f.createErr == nil {
		f.byKey = order
	}
	return f.createErr
}
func (f *orderRepositoryFake) CreateOrderWithPortfolioOperation(_ context.Context, order *domain.Order, operation *domain.PortfolioOperation) error {
	f.created, f.portfolioOperation = order, operation
	if f.createErr == nil {
		f.byKey = order
	}
	return f.createErr
}
func (f *orderRepositoryFake) GetOrderByUserID(context.Context, uuid.UUID, uuid.UUID) (*domain.Order, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.byKey, nil
}
func (f *orderRepositoryFake) GetOrderByIdempotencyKey(context.Context, uuid.UUID, string) (*domain.Order, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.byKey == nil {
		return nil, domain.ErrNotFound
	}
	return f.byKey, nil
}
func (f *orderRepositoryFake) GetOrderHistory(_ context.Context, _ uuid.UUID, filter out.OrderHistoryFilter) ([]domain.Order, error) {
	f.historyFilter = filter
	return f.history, f.getErr
}
func (f *orderRepositoryFake) CancelOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64) (bool, error) {
	return false, nil
}
func (f *orderRepositoryFake) ModifyOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64, int64, *int64, *int64) (bool, error) {
	return false, nil
}
func (f *orderRepositoryFake) TransitionOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64, domain.OrderStatus, domain.OrderStatus) (bool, error) {
	return false, nil
}
func (f *orderRepositoryFake) RecordFill(context.Context, uuid.UUID, uuid.UUID, *domain.Fill, out.FillOrderUpdater) (*domain.Order, bool, error) {
	return nil, false, errors.New("unused")
}
func (f *orderRepositoryFake) GetExpiredOrders(context.Context, time.Time, int) ([]domain.Order, error) {
	return nil, nil
}
func (f *orderRepositoryFake) ExpireOrderIfVersion(context.Context, uuid.UUID, int64, domain.OrderStatus, time.Time) (bool, error) {
	return false, nil
}
func (f *orderRepositoryFake) GetOrdersForRecovery(context.Context, time.Time, out.RecoveryCursor, int) (out.RecoveryOrderPage, error) {
	return out.RecoveryOrderPage{}, f.recoveryErr
}

func TestCreateOrderRejectsInvalidInputAndPropagatesPersistenceError(t *testing.T) {
	store := &orderRepositoryFake{}
	service := NewOrderUseCase(store)
	request := CreateOrderRequest{UserID: uuid.New(), IdempotencyKey: "invalid-1", Symbol: "INFY", Side: domain.OrderSideBuy, Type: domain.OrderTypeLimit, Quantity: 0}
	if _, err := service.CreateOrder(context.Background(), request); !errors.Is(err, ErrInvalidOrderInput) {
		t.Fatalf("invalid request error = %v", err)
	}
	if store.created != nil {
		t.Fatal("invalid order reached repository")
	}

	store.createErr = errors.New("storage unavailable")
	request.Quantity = 1
	price := int64(100)
	request.LimitPricePaise = &price
	if _, err := service.CreateOrder(context.Background(), request); !errors.Is(err, store.createErr) {
		t.Fatalf("repository error = %v, want wrapped storage error", err)
	}
}

func TestCreateOrderCreatesPendingLimitBuyAndReservationIntent(t *testing.T) {
	store := &orderRepositoryFake{}
	service := NewOrderUseCase(store)
	price := int64(1250)
	request := CreateOrderRequest{UserID: uuid.New(), IdempotencyKey: "request-1", Symbol: "INFY", Side: domain.OrderSideBuy, Type: domain.OrderTypeLimit, Quantity: 4, LimitPricePaise: &price}
	order, err := service.CreateOrder(context.Background(), request)
	if err != nil {
		t.Fatalf("CreateOrder() error = %v", err)
	}
	if order.Status != domain.OrderStatusPending || store.walletOperation == nil || store.walletOperation.AmountPaise != 5000 {
		t.Fatalf("order=%+v wallet operation=%+v; want PENDING and 5000 paise reserve intent", order, store.walletOperation)
	}
	if store.walletOperation.OrderID != order.ID || store.walletOperation.UserID != request.UserID {
		t.Fatal("reservation intent is not associated with the new order/user")
	}
	duplicate, err := service.CreateOrder(context.Background(), request)
	if err != nil || duplicate.ID != order.ID {
		t.Fatalf("same-key retry returned order=%+v err=%v", duplicate, err)
	}
	request.Quantity++
	if _, err := service.CreateOrder(context.Background(), request); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed request error = %v, want idempotency conflict", err)
	}
}

func TestCreateLimitSellWritesPortfolioIntentAndKeepsOrderPending(t *testing.T) {
	store := &orderRepositoryFake{}
	service := NewOrderUseCase(store)
	price := int64(2000)
	order, err := service.CreateOrder(context.Background(), CreateOrderRequest{UserID: uuid.New(), IdempotencyKey: "sell-1", Symbol: "TCS", Side: domain.OrderSideSell, Type: domain.OrderTypeLimit, Quantity: 3, LimitPricePaise: &price})
	if err != nil {
		t.Fatalf("CreateOrder() error = %v", err)
	}
	if order.Status != domain.OrderStatusPending || store.portfolioOperation == nil || store.portfolioOperation.Quantity != 3 || store.portfolioOperation.Symbol != "TCS" {
		t.Fatalf("order=%+v Portfolio operation=%+v; want PENDING and matching share reservation intent", order, store.portfolioOperation)
	}
}

func TestGetOrderHistoryAppliesDefaultLimitAndMapsFilters(t *testing.T) {
	store := &orderRepositoryFake{}
	service := NewOrderUseCase(store)
	_, err := service.GetOrderHistory(context.Background(), uuid.New(), GetOrderHistoryRequest{Status: domain.OrderStatusExpired, Symbol: "INFY", Side: domain.OrderSideSell, Type: domain.OrderTypeLimit})
	if err != nil {
		t.Fatalf("GetOrderHistory() error = %v", err)
	}
	if store.historyFilter.Limit != defaultOrderHistoryLimit || store.historyFilter.Status != domain.OrderStatusExpired || store.historyFilter.Symbol != "INFY" {
		t.Fatalf("history filter = %+v", store.historyFilter)
	}
}

func TestRecoveryUseCaseEmptyScanAndRepositoryFailure(t *testing.T) {
	store := &orderRepositoryFake{}
	summary, err := NewRecoveryUseCase(store, 10).Run(context.Background())
	if err != nil || summary.ScannedOrders != 0 || summary.ScanErrors != 0 {
		t.Fatalf("empty recovery summary=%+v err=%v", summary, err)
	}
	store.recoveryErr = errors.New("database unavailable")
	summary, err = NewRecoveryUseCase(store, 10).Run(context.Background())
	if !errors.Is(err, ErrRecoveryRepository) || summary.ScanErrors != 1 {
		t.Fatalf("failed recovery summary=%+v err=%v", summary, err)
	}
}

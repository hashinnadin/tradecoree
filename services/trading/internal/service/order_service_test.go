package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	repository "github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"gorm.io/gorm"
)

type fakeOrderStore struct {
	mu                      sync.Mutex
	orders                  map[string]*model.Order
	fills                   map[string]*model.Fill
	walletOperations        map[uuid.UUID]*model.WalletOperation
	portfolioOperations     map[uuid.UUID]*model.PortfolioOperation
	createErr               error
	lookupErr               error
	getOrderErr             error
	historyErr              error
	historyResult           []model.Order
	historyFilter           repository.OrderHistoryFilter
	historyUserID           uuid.UUID
	cancelErr               error
	cancelConflictOrder     *model.Order
	modifyErr               error
	modifyConflictOrder     *model.Order
	transitionErr           error
	transitionConflictOrder *model.Order
	recordFillErr           error
	recordFillAt            time.Time
	expiryQueryErr          error
	expiryUpdateErr         error
	expiryConflictOrder     *model.Order
	expiryFailID            uuid.UUID
	getOrderBarrier         chan struct{}
	getOrderReady           chan struct{}
	getOrderCalls           int
	lookupBarrier           chan struct{}
	lookupReady             chan struct{}
	lookupCalls             int
}

func newFakeOrderStore() *fakeOrderStore {
	return &fakeOrderStore{
		orders:              make(map[string]*model.Order),
		fills:               make(map[string]*model.Fill),
		walletOperations:    make(map[uuid.UUID]*model.WalletOperation),
		portfolioOperations: make(map[uuid.UUID]*model.PortfolioOperation),
	}
}

func (f *fakeOrderStore) CreateOrder(_ context.Context, order *model.Order) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return f.createErr
	}
	key := fakeStoreKey(order.UserID, order.IdempotencyKey)
	if _, exists := f.orders[key]; exists {
		return repository.ErrDuplicateOrderIdempotencyKey
	}
	if order.ID == uuid.Nil {
		order.ID = uuid.New()
	}
	copy := *order
	f.orders[key] = &copy
	return nil
}

func (f *fakeOrderStore) CreateOrderWithWalletOperation(_ context.Context, order *model.Order, operation *model.WalletOperation) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return f.createErr
	}
	key := fakeStoreKey(order.UserID, order.IdempotencyKey)
	if _, exists := f.orders[key]; exists {
		return repository.ErrDuplicateOrderIdempotencyKey
	}
	if order.ID == uuid.Nil {
		order.ID = uuid.New()
	}
	orderCopy := *order
	f.orders[key] = &orderCopy
	operationCopy := *operation
	f.walletOperations[order.ID] = &operationCopy
	return nil
}

func (f *fakeOrderStore) CreateOrderWithPortfolioOperation(_ context.Context, order *model.Order, operation *model.PortfolioOperation) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return f.createErr
	}
	key := fakeStoreKey(order.UserID, order.IdempotencyKey)
	if _, exists := f.orders[key]; exists {
		return repository.ErrDuplicateOrderIdempotencyKey
	}
	orderCopy := *order
	f.orders[key] = &orderCopy
	operationCopy := *operation
	f.portfolioOperations[order.ID] = &operationCopy
	return nil
}

func (f *fakeOrderStore) GetOrderByIdempotencyKey(
	_ context.Context,
	userID uuid.UUID,
	key string,
) (*model.Order, error) {
	f.mu.Lock()
	barrier := f.lookupBarrier
	waitForBarrier := false
	if barrier != nil && f.lookupCalls < 2 {
		f.lookupCalls++
		waitForBarrier = true
		if f.lookupCalls == 2 {
			close(f.lookupReady)
		}
	}
	f.mu.Unlock()
	if waitForBarrier {
		<-barrier
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	order, exists := f.orders[fakeStoreKey(userID, key)]
	if !exists {
		return nil, gorm.ErrRecordNotFound
	}
	copy := *order
	return &copy, nil
}

func (f *fakeOrderStore) GetOrderByUserID(
	_ context.Context,
	orderID uuid.UUID,
	userID uuid.UUID,
) (*model.Order, error) {
	f.mu.Lock()
	barrier := f.getOrderBarrier
	waitForBarrier := false
	if barrier != nil && f.getOrderCalls < 2 {
		f.getOrderCalls++
		waitForBarrier = true
		if f.getOrderCalls == 2 {
			close(f.getOrderReady)
		}
	}
	f.mu.Unlock()
	if waitForBarrier {
		<-barrier
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getOrderErr != nil {
		return nil, f.getOrderErr
	}
	for _, order := range f.orders {
		if order.ID == orderID && order.UserID == userID {
			copy := *order
			return &copy, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (f *fakeOrderStore) CancelOrderIfVersion(
	_ context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	expectedVersion int64,
) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cancelErr != nil {
		return false, f.cancelErr
	}
	for key, order := range f.orders {
		if order.ID != orderID || order.UserID != userID {
			continue
		}
		if f.cancelConflictOrder != nil {
			copy := *f.cancelConflictOrder
			f.orders[key] = &copy
			f.cancelConflictOrder = nil
			return false, nil
		}
		if order.Version != expectedVersion || !isOrderCancellable(order.Status) {
			return false, nil
		}
		closedAt := time.Now().UTC()
		order.Status = model.OrderStatusCancelled
		order.ClosedAt = &closedAt
		order.UpdatedAt = closedAt
		order.Version++
		return true, nil
	}
	return false, nil
}

func (f *fakeOrderStore) ModifyOrderIfVersion(
	_ context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	expectedVersion int64,
	quantity int64,
	limitPricePaise *int64,
	_ *int64,
) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.modifyErr != nil {
		return false, f.modifyErr
	}
	for key, order := range f.orders {
		if order.ID != orderID || order.UserID != userID {
			continue
		}
		if f.modifyConflictOrder != nil {
			copy := *f.modifyConflictOrder
			f.orders[key] = &copy
			f.modifyConflictOrder = nil
			return false, nil
		}
		if order.Version != expectedVersion || order.Status != model.OrderStatusPending {
			return false, nil
		}
		updatedAt := time.Now().UTC()
		order.Quantity = quantity
		order.LimitPricePaise = copyInt64(limitPricePaise)
		order.UpdatedAt = updatedAt
		order.Version++
		return true, nil
	}
	return false, nil
}

func (f *fakeOrderStore) TransitionOrderIfVersion(
	_ context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	expectedVersion int64,
	from model.OrderStatus,
	to model.OrderStatus,
) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.transitionErr != nil {
		return false, f.transitionErr
	}
	for key, order := range f.orders {
		if order.ID != orderID || order.UserID != userID {
			continue
		}
		if f.transitionConflictOrder != nil {
			copy := *f.transitionConflictOrder
			f.orders[key] = &copy
			f.transitionConflictOrder = nil
			return false, nil
		}
		if order.Version != expectedVersion || order.Status != from {
			return false, nil
		}
		if err := model.ValidateOrderStatusTransition(from, to); err != nil {
			return false, err
		}
		updatedAt := time.Now().UTC()
		order.Status = to
		order.Version++
		order.UpdatedAt = updatedAt
		if to == model.OrderStatusOpen {
			order.AcceptedAt = &updatedAt
		}
		if model.IsTerminalOrderStatus(to) {
			order.ClosedAt = &updatedAt
		}
		return true, nil
	}
	return false, nil
}

func (f *fakeOrderStore) RecordFill(
	_ context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	fill *model.Fill,
	updateOrder repository.FillOrderUpdater,
) (*model.Order, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var current *model.Order
	var orderKey string
	for key, order := range f.orders {
		if order.ID == orderID && order.UserID == userID {
			current = order
			orderKey = key
			break
		}
	}
	if current == nil {
		return nil, false, gorm.ErrRecordNotFound
	}
	if existing, ok := f.fills[fill.ExecutionID]; ok {
		if existing.OrderID != fill.OrderID || existing.Quantity != fill.Quantity || existing.PricePaise != fill.PricePaise {
			return nil, false, repository.ErrDuplicateExecutionID
		}
		copy := *current
		return &copy, false, nil
	}

	prior := make([]model.Fill, 0)
	for _, storedFill := range f.fills {
		if storedFill.OrderID == orderID {
			prior = append(prior, *storedFill)
		}
	}
	updated := *current
	databaseNow := f.recordFillAt
	if databaseNow.IsZero() {
		databaseNow = time.Now().UTC()
	}
	fill.ExecutedAt = databaseNow.UTC()
	if err := updateOrder(&updated, prior, databaseNow); err != nil {
		return nil, false, err
	}
	if f.recordFillErr != nil {
		return nil, false, f.recordFillErr
	}
	updated.UpdatedAt = fill.ExecutedAt.UTC()
	updated.Version++
	if updated.Status == model.OrderStatusFilled {
		closedAt := fill.ExecutedAt.UTC()
		updated.ClosedAt = &closedAt
	}
	if fill.ID == uuid.Nil {
		fill.ID = uuid.New()
	}
	storedFill := *fill
	f.fills[fill.ExecutionID] = &storedFill
	f.orders[orderKey] = &updated
	result := updated
	return &result, true, nil
}

func (f *fakeOrderStore) GetOrderHistory(
	_ context.Context,
	userID uuid.UUID,
	filter repository.OrderHistoryFilter,
) ([]model.Order, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.historyUserID = userID
	f.historyFilter = filter
	if f.historyErr != nil {
		return nil, f.historyErr
	}
	return append([]model.Order(nil), f.historyResult...), nil
}

func (f *fakeOrderStore) GetExpiredOrders(_ context.Context, now time.Time, limit int) ([]model.Order, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.expiryQueryErr != nil {
		return nil, f.expiryQueryErr
	}
	orders := make([]model.Order, 0)
	for _, order := range f.orders {
		if order.ExpireAt == nil || order.ExpireAt.After(now) ||
			(order.TimeInForce != model.TimeInForceDay && order.TimeInForce != model.TimeInForceGTD) {
			continue
		}
		if order.Status != model.OrderStatusPending && order.Status != model.OrderStatusOpen && order.Status != model.OrderStatusPartiallyFilled {
			continue
		}
		orders = append(orders, *order)
	}
	if len(orders) > limit {
		orders = orders[:limit]
	}
	return orders, nil
}

func (f *fakeOrderStore) ExpireOrderIfVersion(
	_ context.Context,
	orderID uuid.UUID,
	expectedVersion int64,
	from model.OrderStatus,
	now time.Time,
) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.expiryUpdateErr != nil {
		return false, f.expiryUpdateErr
	}
	if orderID == f.expiryFailID {
		return false, errors.New("simulated expiry update failure")
	}
	for _, order := range f.orders {
		if order.ID != orderID {
			continue
		}
		if f.expiryConflictOrder != nil {
			copy := *f.expiryConflictOrder
			for key, stored := range f.orders {
				if stored.ID == orderID {
					f.orders[key] = &copy
				}
			}
			f.expiryConflictOrder = nil
			return false, nil
		}
		if order.Version != expectedVersion || order.Status != from || order.ExpireAt == nil || order.ExpireAt.After(now) {
			return false, nil
		}
		if err := model.ValidateOrderStatusTransition(from, model.OrderStatusExpired); err != nil {
			return false, err
		}
		order.Status = model.OrderStatusExpired
		order.ClosedAt = &now
		order.UpdatedAt = now
		order.Version++
		return true, nil
	}
	return false, nil
}

func fakeStoreKey(userID uuid.UUID, key string) string {
	return fmt.Sprintf("%s:%s", userID, key)
}

func validCreateOrderRequest() CreateOrderRequest {
	return CreateOrderRequest{
		UserID:         uuid.New(),
		IdempotencyKey: "request-123",
		Symbol:         "INFY",
		Side:           model.OrderSideBuy,
		Type:           model.OrderTypeMarket,
		Quantity:       10,
	}
}

func TestCreateOrderValidation(t *testing.T) {
	zeroPrice := int64(0)
	overflowPrice := int64(2)
	overflowQuantity := int64(math.MaxInt64)
	valid := validCreateOrderRequest()
	tests := []struct {
		name   string
		change func(*CreateOrderRequest)
	}{
		{name: "missing user", change: func(r *CreateOrderRequest) { r.UserID = uuid.Nil }},
		{name: "invalid symbol", change: func(r *CreateOrderRequest) { r.Symbol = "bad symbol" }},
		{name: "invalid side", change: func(r *CreateOrderRequest) { r.Side = "HOLD" }},
		{name: "invalid type", change: func(r *CreateOrderRequest) { r.Type = "STOP" }},
		{name: "zero quantity", change: func(r *CreateOrderRequest) { r.Quantity = 0 }},
		{name: "negative quantity", change: func(r *CreateOrderRequest) { r.Quantity = -1 }},
		{name: "market with limit", change: func(r *CreateOrderRequest) { r.LimitPricePaise = &zeroPrice }},
		{name: "limit without price", change: func(r *CreateOrderRequest) { r.Type = model.OrderTypeLimit }},
		{name: "limit with nonpositive price", change: func(r *CreateOrderRequest) { r.Type = model.OrderTypeLimit; r.LimitPricePaise = &zeroPrice }},
		{name: "limit amount overflow", change: func(r *CreateOrderRequest) {
			r.Type = model.OrderTypeLimit
			r.LimitPricePaise = &overflowPrice
			r.Quantity = overflowQuantity
		}},
		{name: "empty idempotency key", change: func(r *CreateOrderRequest) { r.IdempotencyKey = "" }},
		{name: "idempotency key too long", change: func(r *CreateOrderRequest) { r.IdempotencyKey = string(make([]byte, 101)) }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := newFakeOrderStore()
			request := valid
			test.change(&request)
			if _, err := NewOrderService(store).CreateOrder(context.Background(), request); !errors.Is(err, ErrInvalidOrderInput) {
				t.Fatalf("CreateOrder() error = %v, want ErrInvalidOrderInput", err)
			}
			if len(store.orders) != 0 {
				t.Fatal("invalid request was persisted")
			}
		})
	}
}

func TestCreateOrderCreatesPendingWithDefaults(t *testing.T) {
	store := newFakeOrderStore()
	order, err := NewOrderService(store).CreateOrder(context.Background(), validCreateOrderRequest())
	if err != nil {
		t.Fatalf("CreateOrder() error = %v", err)
	}
	if order.Status != model.OrderStatusPending || order.Version != 1 || order.TimeInForce != model.TimeInForceGTC || order.ExpireAt != nil {
		t.Fatalf("unexpected initial status/version: %s/%d", order.Status, order.Version)
	}
	if order.FilledQuantity != 0 || order.ReservedCashPaise != 0 || order.ReservedQuantity != 0 {
		t.Fatalf("unexpected initial fill/reservation values: %+v", order)
	}
	if order.ID == uuid.Nil || order.RequestHash == "" || order.AverageFillPricePaise != nil || order.RejectCode != nil {
		t.Fatalf("unexpected initial order values: %+v", order)
	}
}

func TestLimitBuyQueuesReservationAndReturnsPending(t *testing.T) {
	store := newFakeOrderStore()
	price := int64(12345)
	request := validCreateOrderRequest()
	request.Type = model.OrderTypeLimit
	request.LimitPricePaise = &price
	request.Quantity = 3

	order, err := NewOrderService(store).CreateOrder(context.Background(), request)
	if err != nil {
		t.Fatalf("CreateOrder() error = %v", err)
	}
	if order.Status != model.OrderStatusPending || order.ReservedCashPaise != 0 {
		t.Fatalf("initial response = status %s reserved cash %d; want PENDING and 0", order.Status, order.ReservedCashPaise)
	}
	operation := store.walletOperations[order.ID]
	if operation == nil {
		t.Fatal("LIMIT BUY did not create a durable reservation operation")
	}
	if operation.AmountPaise != price*request.Quantity || operation.Status != model.WalletOperationPending ||
		operation.Type != model.WalletOperationReserve || operation.IdempotencyKey == "" {
		t.Fatalf("reservation operation = %+v", operation)
	}
}

func TestLimitSellQueuesPortfolioReservationAndReturnsPending(t *testing.T) {
	store := newFakeOrderStore()
	price := int64(12345)
	request := validCreateOrderRequest()
	request.Side, request.Type, request.LimitPricePaise, request.Quantity = model.OrderSideSell, model.OrderTypeLimit, &price, 3
	order, err := NewOrderService(store).CreateOrder(context.Background(), request)
	if err != nil {
		t.Fatalf("CreateOrder() error = %v", err)
	}
	if order.Status != model.OrderStatusPending || order.ReservedQuantity != 0 {
		t.Fatalf("initial order = status %s reserved quantity %d", order.Status, order.ReservedQuantity)
	}
	op := store.portfolioOperations[order.ID]
	if op == nil {
		t.Fatal("LIMIT SELL did not create a durable Portfolio operation")
	}
	if op.Type != model.PortfolioOperationReserve || op.Status != model.PortfolioOperationPending || op.Symbol != order.Symbol || op.Quantity != order.Quantity || op.UserID != order.UserID || op.IdempotencyKey == "" {
		t.Fatalf("Portfolio reservation operation = %+v", op)
	}
}

func TestLimitSellCreateIsIdempotentAcrossRepeatedRequest(t *testing.T) {
	store := newFakeOrderStore()
	price := int64(4567)
	request := validCreateOrderRequest()
	request.Side, request.Type, request.LimitPricePaise = model.OrderSideSell, model.OrderTypeLimit, &price
	service := NewOrderService(store)
	first, err := service.CreateOrder(context.Background(), request)
	if err != nil {
		t.Fatalf("first CreateOrder() error = %v", err)
	}
	second, err := service.CreateOrder(context.Background(), request)
	if err != nil {
		t.Fatalf("duplicate CreateOrder() error = %v", err)
	}
	if second.ID != first.ID || len(store.portfolioOperations) != 1 {
		t.Fatalf("duplicate returned %s after %s and created %d operations", second.ID, first.ID, len(store.portfolioOperations))
	}
}

func TestCreateOrderTimeInForceOptions(t *testing.T) {
	t.Run("DAY", func(t *testing.T) {
		request := validCreateOrderRequest()
		request.TimeInForce = model.TimeInForceDay
		order, err := NewOrderService(newFakeOrderStore()).CreateOrder(context.Background(), request)
		if err != nil {
			t.Fatalf("CreateOrder(DAY) error = %v", err)
		}
		if order.TimeInForce != model.TimeInForceDay || order.ExpireAt == nil {
			t.Fatalf("DAY order expiry not stored: %+v", order)
		}
		local := order.ExpireAt.In(indiaLocation)
		if local.Hour() != 15 || local.Minute() != 30 || local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
			t.Fatalf("DAY expiry = %s, want weekday 15:30 IST", local)
		}
	})
	t.Run("GTD", func(t *testing.T) {
		request := validCreateOrderRequest()
		request.TimeInForce = model.TimeInForceGTD
		requestedExpiry := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
		request.ExpireAt = &requestedExpiry
		order, err := NewOrderService(newFakeOrderStore()).CreateOrder(context.Background(), request)
		if err != nil {
			t.Fatalf("CreateOrder(GTD) error = %v", err)
		}
		if order.TimeInForce != model.TimeInForceGTD || order.ExpireAt == nil || !order.ExpireAt.Equal(requestedExpiry) {
			t.Fatalf("GTD expiry = %+v, want %s", order.ExpireAt, requestedExpiry)
		}
	})
	t.Run("rejects invalid expiry", func(t *testing.T) {
		request := validCreateOrderRequest()
		request.TimeInForce = model.TimeInForceGTD
		past := time.Now().UTC().Add(-time.Second)
		request.ExpireAt = &past
		if _, err := NewOrderService(newFakeOrderStore()).CreateOrder(context.Background(), request); !errors.Is(err, ErrInvalidOrderInput) {
			t.Fatalf("past GTD expiry error = %v, want ErrInvalidOrderInput", err)
		}
	})
}

func TestResolveDayExpiryBoundaryAndWeekend(t *testing.T) {
	friday := time.Date(2026, time.November, 13, 10, 0, 0, 0, indiaLocation)
	expiry, err := resolveOrderExpiry(model.TimeInForceDay, nil, friday.UTC())
	if err != nil {
		t.Fatal(err)
	}
	wantSameDay := time.Date(2026, time.November, 13, 15, 30, 0, 0, indiaLocation)
	if !expiry.Equal(wantSameDay) {
		t.Fatalf("DAY expiry = %s, want %s", expiry.In(indiaLocation), wantSameDay)
	}
	afterClose := time.Date(2026, time.November, 13, 15, 30, 0, 0, indiaLocation)
	expiry, err = resolveOrderExpiry(model.TimeInForceDay, nil, afterClose.UTC())
	if err != nil {
		t.Fatal(err)
	}
	wantMonday := time.Date(2026, time.November, 16, 15, 30, 0, 0, indiaLocation)
	if !expiry.Equal(wantMonday) {
		t.Fatalf("post-close DAY expiry = %s, want %s", expiry.In(indiaLocation), wantMonday)
	}
}

func TestExpireOrdersStatusAndTimeInForceRules(t *testing.T) {
	now := time.Date(2026, time.January, 5, 10, 0, 0, 0, time.UTC)
	store := newFakeOrderStore()
	open := openExecutionOrder(5)
	open.TimeInForce = model.TimeInForceGTD
	open.ExpireAt = timePointer(now)
	seedFakeOrder(store, open)

	partial := openExecutionOrder(10)
	partial.Status = model.OrderStatusPartiallyFilled
	partial.FilledQuantity = 4
	partial.TimeInForce = model.TimeInForceDay
	partial.ExpireAt = timePointer(now)
	seedFakeOrder(store, partial)
	store.fills["preserve-fill"] = &model.Fill{ID: uuid.New(), OrderID: partial.ID, ExecutionID: "preserve-fill", Quantity: 4, PricePaise: 500}

	gtc := openExecutionOrder(2)
	gtc.TimeInForce = model.TimeInForceGTC
	gtc.ExpireAt = nil
	seedFakeOrder(store, gtc)
	reserved := openExecutionOrder(2)
	reserved.Status = model.OrderStatusReserved
	reserved.TimeInForce = model.TimeInForceGTD
	reserved.ExpireAt = timePointer(now)
	seedFakeOrder(store, reserved)
	filled := openExecutionOrder(2)
	filled.Status = model.OrderStatusFilled
	filled.FilledQuantity = filled.Quantity
	filled.TimeInForce = model.TimeInForceGTD
	filled.ExpireAt = timePointer(now)
	seedFakeOrder(store, filled)
	cancelled := openExecutionOrder(2)
	cancelled.Status = model.OrderStatusCancelled
	cancelled.TimeInForce = model.TimeInForceGTD
	cancelled.ExpireAt = timePointer(now)
	seedFakeOrder(store, cancelled)

	count, err := NewOrderService(store).ExpireOrders(context.Background(), now, 20)
	if err != nil || count != 2 {
		t.Fatalf("ExpireOrders() = %d, %v; want 2, nil", count, err)
	}
	currentOpen, _ := store.GetOrderByUserID(context.Background(), open.ID, open.UserID)
	currentPartial, _ := store.GetOrderByUserID(context.Background(), partial.ID, partial.UserID)
	currentGTC, _ := store.GetOrderByUserID(context.Background(), gtc.ID, gtc.UserID)
	currentReserved, _ := store.GetOrderByUserID(context.Background(), reserved.ID, reserved.UserID)
	if currentOpen.Status != model.OrderStatusExpired || currentOpen.ClosedAt == nil || currentOpen.Version != open.Version+1 {
		t.Fatalf("OPEN order not safely expired: %+v", currentOpen)
	}
	if currentPartial.Status != model.OrderStatusExpired || currentPartial.FilledQuantity != 4 || currentPartial.Version != partial.Version+1 {
		t.Fatalf("partial order history was not preserved: %+v", currentPartial)
	}
	if len(store.fills) != 1 || store.fills["preserve-fill"] == nil {
		t.Fatal("expiry changed existing fill records")
	}
	currentFilled, _ := store.GetOrderByUserID(context.Background(), filled.ID, filled.UserID)
	currentCancelled, _ := store.GetOrderByUserID(context.Background(), cancelled.ID, cancelled.UserID)
	if currentGTC.Status != model.OrderStatusOpen || currentReserved.Status != model.OrderStatusReserved ||
		currentFilled.Status != model.OrderStatusFilled || currentCancelled.Status != model.OrderStatusCancelled {
		t.Fatalf("ineligible order was expired: GTC=%s RESERVED=%s FILLED=%s CANCELLED=%s", currentGTC.Status, currentReserved.Status, currentFilled.Status, currentCancelled.Status)
	}
}

func TestExpireOrdersPendingAndExpiryBoundary(t *testing.T) {
	now := time.Date(2026, time.January, 5, 10, 0, 0, 0, time.UTC)
	store := newFakeOrderStore()
	order := &model.Order{ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "pending-expiry", Status: model.OrderStatusPending, Version: 1, TimeInForce: model.TimeInForceGTD, ExpireAt: timePointer(now)}
	seedFakeOrder(store, order)
	count, err := NewOrderService(store).ExpireOrders(context.Background(), now, 10)
	if err != nil || count != 1 {
		t.Fatalf("expiry exactly at boundary = %d, %v; want 1, nil", count, err)
	}
	current, _ := store.GetOrderByUserID(context.Background(), order.ID, order.UserID)
	if current.Status != model.OrderStatusExpired {
		t.Fatalf("PENDING status = %s, want EXPIRED", current.Status)
	}
}

func TestExpireOrdersRepeatedAttemptIsIdempotent(t *testing.T) {
	now := time.Now().UTC()
	store := newFakeOrderStore()
	order := openExecutionOrder(4)
	order.TimeInForce = model.TimeInForceGTD
	order.ExpireAt = timePointer(now)
	seedFakeOrder(store, order)
	service := NewOrderService(store)
	first, err := service.ExpireOrders(context.Background(), now, 10)
	if err != nil || first != 1 {
		t.Fatalf("first expiry = %d, %v", first, err)
	}
	second, err := service.ExpireOrders(context.Background(), now, 10)
	if err != nil || second != 0 {
		t.Fatalf("repeated expiry = %d, %v; want 0, nil", second, err)
	}
}

func TestExpireOrdersContinuesAfterOrderError(t *testing.T) {
	now := time.Now().UTC()
	store := newFakeOrderStore()
	first := openExecutionOrder(1)
	first.TimeInForce, first.ExpireAt = model.TimeInForceGTD, timePointer(now)
	second := openExecutionOrder(1)
	second.TimeInForce, second.ExpireAt = model.TimeInForceGTD, timePointer(now)
	seedFakeOrder(store, first)
	seedFakeOrder(store, second)
	store.expiryFailID = first.ID
	count, err := NewOrderService(store).ExpireOrders(context.Background(), now, 10)
	if err == nil || count != 1 {
		t.Fatalf("expiry batch = %d, %v; want one success and one reported error", count, err)
	}
	firstCurrent, _ := store.GetOrderByUserID(context.Background(), first.ID, first.UserID)
	secondCurrent, _ := store.GetOrderByUserID(context.Background(), second.ID, second.UserID)
	if firstCurrent.Status != model.OrderStatusOpen || secondCurrent.Status != model.OrderStatusExpired {
		t.Fatalf("one update failure prevented later candidate: first=%s second=%s", firstCurrent.Status, secondCurrent.Status)
	}
}

func TestExpireVersusConcurrentFillAndVersionConflict(t *testing.T) {
	t.Run("fill wins compare-and-set", func(t *testing.T) {
		now := time.Now().UTC()
		store := newFakeOrderStore()
		order := openExecutionOrder(3)
		order.TimeInForce, order.ExpireAt = model.TimeInForceGTD, timePointer(now)
		seedFakeOrder(store, order)
		store.expiryConflictOrder = &model.Order{ID: order.ID, UserID: order.UserID, IdempotencyKey: order.IdempotencyKey, Status: model.OrderStatusFilled, FilledQuantity: 3, Version: order.Version + 1, TimeInForce: model.TimeInForceGTD, ExpireAt: order.ExpireAt}
		count, err := NewOrderService(store).ExpireOrders(context.Background(), now, 10)
		if err != nil || count != 0 {
			t.Fatalf("concurrent version conflict = %d, %v; want no expiry", count, err)
		}
		current, _ := store.GetOrderByUserID(context.Background(), order.ID, order.UserID)
		if current.Status != model.OrderStatusFilled || current.FilledQuantity != 3 {
			t.Fatalf("expiry overwrote concurrent fill: %+v", current)
		}
	})

	t.Run("simultaneous fill and expiry", func(t *testing.T) {
		now := time.Now().UTC()
		store := newFakeOrderStore()
		order := openExecutionOrder(3)
		order.TimeInForce, order.ExpireAt = model.TimeInForceGTD, timePointer(now)
		seedFakeOrder(store, order)
		service := NewOrderService(store)
		start := make(chan struct{})
		errs := make(chan error, 2)
		go func() {
			<-start
			_, err := service.ExpireOrders(context.Background(), now, 10)
			errs <- err
		}()
		go func() {
			<-start
			_, err := service.RecordExecution(context.Background(), RecordExecutionRequest{
				UserID: order.UserID, OrderID: order.ID, ExecutionID: "expiry-race-fill", Quantity: 3, PricePaise: 100,
			})
			errs <- err
		}()
		close(start)
		<-errs
		<-errs
		current, _ := store.GetOrderByUserID(context.Background(), order.ID, order.UserID)
		if current.Status != model.OrderStatusFilled && current.Status != model.OrderStatusExpired {
			t.Fatalf("race left unexpected status %s", current.Status)
		}
		if current.Status == model.OrderStatusFilled && current.FilledQuantity != order.Quantity {
			t.Fatalf("filled quantity lost in race: %+v", current)
		}
	})
}

func timePointer(value time.Time) *time.Time { return &value }

func TestCreateOrderIdempotency(t *testing.T) {
	store := newFakeOrderStore()
	service := NewOrderService(store)
	request := validCreateOrderRequest()

	first, err := service.CreateOrder(context.Background(), request)
	if err != nil {
		t.Fatalf("first CreateOrder() error = %v", err)
	}
	second, err := service.CreateOrder(context.Background(), request)
	if err != nil {
		t.Fatalf("retry CreateOrder() error = %v", err)
	}
	if first.ID != second.ID || len(store.orders) != 1 {
		t.Fatalf("retry did not return the original order: first=%s second=%s count=%d", first.ID, second.ID, len(store.orders))
	}

	request.Quantity++
	if _, err := service.CreateOrder(context.Background(), request); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed request error = %v, want ErrIdempotencyConflict", err)
	}
}

func TestCreateOrderConcurrentDuplicateRequests(t *testing.T) {
	store := newFakeOrderStore()
	store.lookupBarrier = make(chan struct{})
	store.lookupReady = make(chan struct{})
	service := NewOrderService(store)
	request := validCreateOrderRequest()

	results := make(chan *model.Order, 2)
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			order, err := service.CreateOrder(context.Background(), request)
			results <- order
			errs <- err
		}()
	}
	<-store.lookupReady
	close(store.lookupBarrier)

	first, second := <-results, <-results
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent CreateOrder() error = %v", err)
		}
	}
	if first.ID != second.ID || len(store.orders) != 1 {
		t.Fatalf("concurrent duplicate created multiple orders: %s, %s; count=%d", first.ID, second.ID, len(store.orders))
	}
}

func TestCreateOrderRepositoryFailures(t *testing.T) {
	t.Run("lookup failure", func(t *testing.T) {
		store := newFakeOrderStore()
		store.lookupErr = errors.New("lookup unavailable")
		_, err := NewOrderService(store).CreateOrder(context.Background(), validCreateOrderRequest())
		if err == nil || !errors.Is(err, store.lookupErr) {
			t.Fatalf("CreateOrder() error = %v, want wrapped lookup error", err)
		}
	})

	t.Run("create failure", func(t *testing.T) {
		store := newFakeOrderStore()
		store.createErr = errors.New("insert unavailable")
		_, err := NewOrderService(store).CreateOrder(context.Background(), validCreateOrderRequest())
		if err == nil || !errors.Is(err, store.createErr) {
			t.Fatalf("CreateOrder() error = %v, want wrapped create error", err)
		}
	})
}

func TestCreateOrderRejectsDifferentRequestForExistingKey(t *testing.T) {
	store := newFakeOrderStore()
	service := NewOrderService(store)
	request := validCreateOrderRequest()
	if _, err := service.CreateOrder(context.Background(), request); err != nil {
		t.Fatalf("initial CreateOrder() error = %v", err)
	}

	request.Quantity++
	if _, err := service.CreateOrder(context.Background(), request); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("CreateOrder() error = %v, want ErrIdempotencyConflict", err)
	}
}

func TestCreateOrderResolvesRepositoryDuplicate(t *testing.T) {
	store := newFakeOrderStore()
	service := NewOrderService(store)
	request := validCreateOrderRequest()
	requestHash, err := hashCreateOrderRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	stored := &model.Order{
		ID:             uuid.New(),
		UserID:         request.UserID,
		IdempotencyKey: request.IdempotencyKey,
		RequestHash:    requestHash,
		Status:         model.OrderStatusPending,
	}
	store.orders[fakeStoreKey(request.UserID, request.IdempotencyKey)] = stored
	store.createErr = repository.ErrDuplicateOrderIdempotencyKey

	order, err := service.CreateOrder(context.Background(), request)
	if err != nil {
		t.Fatalf("CreateOrder() error = %v", err)
	}
	if order.ID != stored.ID {
		t.Fatalf("CreateOrder() ID = %s, want existing ID %s", order.ID, stored.ID)
	}
}

func seedFakeOrder(store *fakeOrderStore, order *model.Order) {
	store.mu.Lock()
	defer store.mu.Unlock()
	copy := *order
	store.orders[fakeStoreKey(order.UserID, order.IdempotencyKey)] = &copy
}

func TestCancelOrderSuccessfully(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "cancel-one",
		Status: model.OrderStatusOpen, Quantity: 10, Version: 3,
	}
	seedFakeOrder(store, order)

	cancelled, err := NewOrderService(store).CancelOrder(context.Background(), order.UserID, order.ID)
	if err != nil {
		t.Fatalf("CancelOrder() error = %v", err)
	}
	if cancelled.Status != model.OrderStatusCancelled || cancelled.Version != 4 || cancelled.ClosedAt == nil {
		t.Fatalf("unexpected cancelled order: %+v", cancelled)
	}
}

func TestCancelPartiallyFilledOrderPreservesFilledQuantity(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "cancel-partial",
		Status: model.OrderStatusPartiallyFilled, Quantity: 10, FilledQuantity: 4,
		ReservedQuantity: 6, Version: 2,
	}
	seedFakeOrder(store, order)

	cancelled, err := NewOrderService(store).CancelOrder(context.Background(), order.UserID, order.ID)
	if err != nil {
		t.Fatalf("CancelOrder() error = %v", err)
	}
	if cancelled.Status != model.OrderStatusCancelled || cancelled.FilledQuantity != 4 || cancelled.Quantity != 10 {
		t.Fatalf("cancellation changed filled/requested quantity: %+v", cancelled)
	}
}

func TestCancelAlreadyCancelledOrderIsIdempotent(t *testing.T) {
	store := newFakeOrderStore()
	closedAt := time.Now().UTC().Add(-time.Minute)
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "cancel-twice",
		Status: model.OrderStatusCancelled, Quantity: 5, FilledQuantity: 1,
		ClosedAt: &closedAt, Version: 5,
	}
	seedFakeOrder(store, order)

	cancelled, err := NewOrderService(store).CancelOrder(context.Background(), order.UserID, order.ID)
	if err != nil {
		t.Fatalf("repeat CancelOrder() error = %v", err)
	}
	if cancelled.Version != order.Version || cancelled.ClosedAt == nil || !cancelled.ClosedAt.Equal(closedAt) {
		t.Fatalf("repeat cancellation modified the order: %+v", cancelled)
	}
}

func TestCancelFilledOrRejectedOrderIsNotAllowed(t *testing.T) {
	for _, status := range []model.OrderStatus{model.OrderStatusFilled, model.OrderStatusRejected} {
		t.Run(string(status), func(t *testing.T) {
			store := newFakeOrderStore()
			order := &model.Order{
				ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "terminal-" + string(status),
				Status: status, Quantity: 5, FilledQuantity: 5, Version: 2,
			}
			seedFakeOrder(store, order)
			if _, err := NewOrderService(store).CancelOrder(context.Background(), order.UserID, order.ID); !errors.Is(err, ErrOrderCancellationNotAllowed) {
				t.Fatalf("CancelOrder() error = %v, want ErrOrderCancellationNotAllowed", err)
			}
		})
	}
}

func TestCancelOrderValidatesUUIDsAndUserOwnership(t *testing.T) {
	service := NewOrderService(newFakeOrderStore())
	validID := uuid.New()
	if _, err := service.CancelOrder(context.Background(), uuid.Nil, validID); !errors.Is(err, ErrInvalidOrderInput) {
		t.Fatalf("nil user ID error = %v", err)
	}
	if _, err := service.CancelOrder(context.Background(), uuid.New(), uuid.Nil); !errors.Is(err, ErrInvalidOrderInput) {
		t.Fatalf("nil order ID error = %v", err)
	}

	store := newFakeOrderStore()
	owner := uuid.New()
	order := &model.Order{
		ID: uuid.New(), UserID: owner, IdempotencyKey: "private-order", Status: model.OrderStatusOpen,
	}
	seedFakeOrder(store, order)
	if _, err := NewOrderService(store).CancelOrder(context.Background(), uuid.New(), order.ID); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("other user's order error = %v, want ErrOrderNotFound", err)
	}
}

func TestConcurrentCancelRequestsAreIdempotent(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "cancel-race",
		Status: model.OrderStatusOpen, Quantity: 8, Version: 1,
	}
	seedFakeOrder(store, order)
	store.getOrderBarrier = make(chan struct{})
	store.getOrderReady = make(chan struct{})
	service := NewOrderService(store)

	results := make(chan *model.Order, 2)
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			result, err := service.CancelOrder(context.Background(), order.UserID, order.ID)
			results <- result
			errs <- err
		}()
	}
	<-store.getOrderReady
	close(store.getOrderBarrier)

	first, second := <-results, <-results
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent CancelOrder() error = %v", err)
		}
	}
	if first.Status != model.OrderStatusCancelled || second.Status != model.OrderStatusCancelled || first.Version != 2 || second.Version != 2 {
		t.Fatalf("concurrent cancellations returned inconsistent results: first=%+v second=%+v", first, second)
	}
}

func TestCancelOrderDoesNotOverwriteConcurrentFill(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "cancel-vs-fill",
		Status: model.OrderStatusOpen, Quantity: 10, Version: 1,
	}
	seedFakeOrder(store, order)
	concurrentlyFilled := *order
	concurrentlyFilled.Status = model.OrderStatusPartiallyFilled
	concurrentlyFilled.FilledQuantity = 3
	concurrentlyFilled.Version = 2
	store.cancelConflictOrder = &concurrentlyFilled

	if _, err := NewOrderService(store).CancelOrder(context.Background(), order.UserID, order.ID); !errors.Is(err, ErrOrderCancellationConflict) {
		t.Fatalf("CancelOrder() error = %v, want ErrOrderCancellationConflict", err)
	}
	current, err := store.GetOrderByUserID(context.Background(), order.ID, order.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != model.OrderStatusPartiallyFilled || current.FilledQuantity != 3 || current.Version != 2 {
		t.Fatalf("concurrent fill was overwritten: %+v", current)
	}
}

func TestCancelOrderRepositoryErrors(t *testing.T) {
	t.Run("initial read", func(t *testing.T) {
		store := newFakeOrderStore()
		store.getOrderErr = errors.New("read failed")
		if _, err := NewOrderService(store).CancelOrder(context.Background(), uuid.New(), uuid.New()); err == nil || !errors.Is(err, store.getOrderErr) {
			t.Fatalf("CancelOrder() error = %v, want wrapped read error", err)
		}
	})

	t.Run("conditional update", func(t *testing.T) {
		store := newFakeOrderStore()
		order := &model.Order{
			ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "cancel-db-error",
			Status: model.OrderStatusOpen, Version: 1,
		}
		seedFakeOrder(store, order)
		store.cancelErr = errors.New("update failed")
		if _, err := NewOrderService(store).CancelOrder(context.Background(), order.UserID, order.ID); err == nil || !errors.Is(err, store.cancelErr) {
			t.Fatalf("CancelOrder() error = %v, want wrapped update error", err)
		}
	})
}

func TestModifyOrderSuccessfully(t *testing.T) {
	store := newFakeOrderStore()
	oldPrice := int64(12345)
	newPrice := int64(12500)
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "modify-success",
		Symbol: "INFY", Side: model.OrderSideBuy, Type: model.OrderTypeLimit,
		Status: model.OrderStatusPending, Quantity: 10, FilledQuantity: 0,
		LimitPricePaise: &oldPrice, ReservedCashPaise: 0, Version: 4,
	}
	seedFakeOrder(store, order)
	newQuantity := int64(15)

	modified, err := NewOrderService(store).ModifyOrder(
		context.Background(), order.UserID, order.ID, order.Version,
		ModifyOrderRequest{Quantity: &newQuantity, LimitPricePaise: &newPrice},
	)
	if err != nil {
		t.Fatalf("ModifyOrder() error = %v", err)
	}
	if modified.Quantity != newQuantity || modified.LimitPricePaise == nil || *modified.LimitPricePaise != newPrice {
		t.Fatalf("modified values were not applied: %+v", modified)
	}
	if modified.Version != order.Version+1 || modified.Status != order.Status || modified.FilledQuantity != order.FilledQuantity ||
		modified.Symbol != order.Symbol || modified.Side != order.Side || modified.Type != order.Type {
		t.Fatalf("modification changed protected fields or missed version bump: %+v", modified)
	}
}

func TestModifyOrderPreservesOmittedFields(t *testing.T) {
	store := newFakeOrderStore()
	price := int64(12345)
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "modify-quantity-only",
		Symbol: "INFY", Side: model.OrderSideSell, Type: model.OrderTypeLimit,
		Status: model.OrderStatusPending, Quantity: 10, FilledQuantity: 2,
		LimitPricePaise: &price, Version: 1,
	}
	seedFakeOrder(store, order)
	newQuantity := int64(12)

	modified, err := NewOrderService(store).ModifyOrder(
		context.Background(), order.UserID, order.ID, order.Version,
		ModifyOrderRequest{Quantity: &newQuantity},
	)
	if err != nil {
		t.Fatalf("ModifyOrder() error = %v", err)
	}
	if modified.Quantity != newQuantity || modified.LimitPricePaise == nil || *modified.LimitPricePaise != price || modified.FilledQuantity != 2 {
		t.Fatalf("omitted or filled fields were not preserved: %+v", modified)
	}
}

func TestModifyOrderRejectsInvalidInput(t *testing.T) {
	zero, negative := int64(0), int64(-10)
	validQuantity := int64(11)
	tests := []struct {
		name    string
		userID  uuid.UUID
		orderID uuid.UUID
		version int64
		request ModifyOrderRequest
		order   *model.Order
	}{
		{name: "nil user", userID: uuid.Nil, orderID: uuid.New(), version: 1, request: ModifyOrderRequest{Quantity: &validQuantity}},
		{name: "nil order", userID: uuid.New(), orderID: uuid.Nil, version: 1, request: ModifyOrderRequest{Quantity: &validQuantity}},
		{name: "invalid expected version", userID: uuid.New(), orderID: uuid.New(), version: 0, request: ModifyOrderRequest{Quantity: &validQuantity}},
		{name: "empty modification", userID: uuid.New(), orderID: uuid.New(), version: 1, request: ModifyOrderRequest{}},
		{name: "zero quantity", userID: uuid.New(), orderID: uuid.New(), version: 1, request: ModifyOrderRequest{Quantity: &zero}},
		{name: "negative quantity", userID: uuid.New(), orderID: uuid.New(), version: 1, request: ModifyOrderRequest{Quantity: &negative}},
		{name: "zero limit price", userID: uuid.New(), orderID: uuid.New(), version: 1, request: ModifyOrderRequest{LimitPricePaise: &zero}},
		{name: "negative limit price", userID: uuid.New(), orderID: uuid.New(), version: 1, request: ModifyOrderRequest{LimitPricePaise: &negative}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := newFakeOrderStore()
			service := NewOrderService(store)
			if _, err := service.ModifyOrder(context.Background(), test.userID, test.orderID, test.version, test.request); !errors.Is(err, ErrInvalidOrderModification) {
				t.Fatalf("ModifyOrder() error = %v, want ErrInvalidOrderModification", err)
			}
		})
	}

	t.Run("market price cannot be modified", func(t *testing.T) {
		store := newFakeOrderStore()
		order := &model.Order{ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "market-price", Type: model.OrderTypeMarket, Status: model.OrderStatusPending, Quantity: 5, Version: 1}
		seedFakeOrder(store, order)
		price := int64(100)
		if _, err := NewOrderService(store).ModifyOrder(context.Background(), order.UserID, order.ID, 1, ModifyOrderRequest{LimitPricePaise: &price}); !errors.Is(err, ErrInvalidOrderModification) {
			t.Fatalf("ModifyOrder() error = %v, want ErrInvalidOrderModification", err)
		}
	})
}

func TestModifyOrderMissingAndWrongUser(t *testing.T) {
	store := newFakeOrderStore()
	service := NewOrderService(store)
	userID, orderID := uuid.New(), uuid.New()
	quantity := int64(6)
	request := ModifyOrderRequest{Quantity: &quantity}
	if _, err := service.ModifyOrder(context.Background(), userID, orderID, 1, request); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("missing order error = %v, want ErrOrderNotFound", err)
	}

	order := &model.Order{ID: orderID, UserID: userID, IdempotencyKey: "modify-private", Status: model.OrderStatusPending, Quantity: 5, Version: 1}
	seedFakeOrder(store, order)
	if _, err := service.ModifyOrder(context.Background(), uuid.New(), orderID, 1, request); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("wrong user's order error = %v, want ErrOrderNotFound", err)
	}
}

func TestModifyOrderRejectsUnsafeStatuses(t *testing.T) {
	statuses := []model.OrderStatus{
		model.OrderStatusFilled, model.OrderStatusCancelled, model.OrderStatusRejected,
		model.OrderStatusReserved, model.OrderStatusOpen, model.OrderStatusPartiallyFilled,
	}
	for _, status := range statuses {
		t.Run(string(status), func(t *testing.T) {
			store := newFakeOrderStore()
			order := &model.Order{
				ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "modify-" + string(status),
				Status: status, Quantity: 10, FilledQuantity: 2, Version: 1,
			}
			seedFakeOrder(store, order)
			quantity := int64(12)
			if _, err := NewOrderService(store).ModifyOrder(context.Background(), order.UserID, order.ID, 1, ModifyOrderRequest{Quantity: &quantity}); !errors.Is(err, ErrOrderModificationNotAllowed) {
				t.Fatalf("ModifyOrder() error = %v, want ErrOrderModificationNotAllowed", err)
			}
		})
	}
}

func TestModifyOrderCannotReduceBelowFilledQuantity(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "modify-filled-quantity",
		Type: model.OrderTypeMarket, Status: model.OrderStatusPending,
		Quantity: 10, FilledQuantity: 4, Version: 1,
	}
	seedFakeOrder(store, order)
	newQuantity := int64(3)
	if _, err := NewOrderService(store).ModifyOrder(context.Background(), order.UserID, order.ID, 1, ModifyOrderRequest{Quantity: &newQuantity}); !errors.Is(err, ErrInvalidOrderModification) {
		t.Fatalf("ModifyOrder() error = %v, want ErrInvalidOrderModification", err)
	}
}

func TestModifyOrderDetectsConcurrentModification(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "modify-race",
		Type: model.OrderTypeMarket, Status: model.OrderStatusPending,
		Quantity: 10, Version: 1,
	}
	seedFakeOrder(store, order)
	concurrent := *order
	concurrent.Quantity = 14
	concurrent.Version = 2
	store.modifyConflictOrder = &concurrent
	requestedQuantity := int64(20)

	if _, err := NewOrderService(store).ModifyOrder(
		context.Background(), order.UserID, order.ID, order.Version,
		ModifyOrderRequest{Quantity: &requestedQuantity},
	); !errors.Is(err, ErrOrderModificationConflict) {
		t.Fatalf("ModifyOrder() error = %v, want ErrOrderModificationConflict", err)
	}
	current, err := store.GetOrderByUserID(context.Background(), order.ID, order.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Quantity != 14 || current.Version != 2 {
		t.Fatalf("concurrent modification was overwritten: %+v", current)
	}
}

func TestModifyOrderRepositoryErrors(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "modify-db-error",
		Type: model.OrderTypeMarket, Status: model.OrderStatusPending,
		Quantity: 10, Version: 1,
	}
	seedFakeOrder(store, order)
	store.modifyErr = errors.New("update failed")
	quantity := int64(12)
	if _, err := NewOrderService(store).ModifyOrder(context.Background(), order.UserID, order.ID, 1, ModifyOrderRequest{Quantity: &quantity}); err == nil || !errors.Is(err, store.modifyErr) {
		t.Fatalf("ModifyOrder() error = %v, want wrapped repository error", err)
	}
}

func TestTransitionOrderAllowsNonExecutionTransitions(t *testing.T) {
	transitions := []struct {
		from model.OrderStatus
		to   model.OrderStatus
	}{
		{model.OrderStatusPending, model.OrderStatusReserved},
		{model.OrderStatusPending, model.OrderStatusCancelled},
		{model.OrderStatusPending, model.OrderStatusRejected},
		{model.OrderStatusReserved, model.OrderStatusOpen},
		{model.OrderStatusReserved, model.OrderStatusCancelled},
		{model.OrderStatusReserved, model.OrderStatusRejected},
		{model.OrderStatusOpen, model.OrderStatusCancelled},
		{model.OrderStatusPartiallyFilled, model.OrderStatusCancelled},
	}
	for _, transition := range transitions {
		t.Run(string(transition.from)+"_to_"+string(transition.to), func(t *testing.T) {
			store := newFakeOrderStore()
			order := &model.Order{
				ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "transition-" + string(transition.from) + string(transition.to),
				Status: transition.from, Version: 7,
			}
			if transition.to == model.OrderStatusOpen {
				order.Type, order.Side, order.Quantity, order.ReservedCashPaise = model.OrderTypeLimit, model.OrderSideBuy, 1, 1
			}
			seedFakeOrder(store, order)

			result, err := NewOrderService(store).TransitionOrder(context.Background(), order.UserID, order.ID, order.Version, transition.to)
			if err != nil {
				t.Fatalf("TransitionOrder() error = %v", err)
			}
			if result.Status != transition.to || result.Version != order.Version+1 {
				t.Fatalf("unexpected transitioned order: %+v", result)
			}
			if model.IsTerminalOrderStatus(transition.to) && result.ClosedAt == nil {
				t.Fatalf("terminal status %s did not set ClosedAt", transition.to)
			}
			if transition.to == model.OrderStatusOpen && result.AcceptedAt == nil {
				t.Fatal("opening an order did not set AcceptedAt")
			}
		})
	}
}

func TestTransitionOrderRequiresExecutionForFillStates(t *testing.T) {
	for _, nextStatus := range []model.OrderStatus{model.OrderStatusPartiallyFilled, model.OrderStatusFilled} {
		t.Run(string(nextStatus), func(t *testing.T) {
			store := newFakeOrderStore()
			order := &model.Order{
				ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "transition-execution-" + string(nextStatus),
				Status: model.OrderStatusOpen, Quantity: 5, Version: 1,
			}
			seedFakeOrder(store, order)
			if _, err := NewOrderService(store).TransitionOrder(
				context.Background(), order.UserID, order.ID, order.Version, nextStatus,
			); !errors.Is(err, ErrOrderTransitionRequiresExecution) {
				t.Fatalf("TransitionOrder() error = %v, want ErrOrderTransitionRequiresExecution", err)
			}
			current, err := store.GetOrderByUserID(context.Background(), order.ID, order.UserID)
			if err != nil {
				t.Fatal(err)
			}
			if current.Status != model.OrderStatusOpen || current.Version != order.Version {
				t.Fatalf("rejected fill transition changed the order: %+v", current)
			}
		})
	}
}

func TestLimitBuyCanOpenAfterWalletReservation(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "limit-buy-not-opened",
		Side: model.OrderSideBuy, Type: model.OrderTypeLimit,
		Status: model.OrderStatusReserved, ReservedCashPaise: 1000, Version: 2,
	}
	seedFakeOrder(store, order)
	updated, err := NewOrderService(store).TransitionOrder(context.Background(), order.UserID, order.ID, order.Version, model.OrderStatusOpen)
	if err != nil {
		t.Fatalf("TransitionOrder() error = %v", err)
	}
	current, err := store.GetOrderByUserID(context.Background(), order.ID, order.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != model.OrderStatusOpen || current.Status != model.OrderStatusOpen || current.Version != order.Version+1 || current.AcceptedAt == nil {
		t.Fatalf("reserved order was not activated: %+v", current)
	}
}

func TestLimitOrderCannotOpenWithoutReservation(t *testing.T) {
	for _, side := range []model.OrderSide{model.OrderSideBuy, model.OrderSideSell} {
		t.Run(string(side), func(t *testing.T) {
			store := newFakeOrderStore()
			order := &model.Order{ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "unreserved-" + string(side),
				Side: side, Type: model.OrderTypeLimit, Status: model.OrderStatusReserved, Quantity: 2, Version: 1}
			seedFakeOrder(store, order)
			_, err := NewOrderService(store).TransitionOrder(context.Background(), order.UserID, order.ID, order.Version, model.OrderStatusOpen)
			if (side == model.OrderSideBuy && !errors.Is(err, ErrWalletReservationRequired)) ||
				(side == model.OrderSideSell && !errors.Is(err, ErrPortfolioReservationRequired)) {
				t.Fatalf("TransitionOrder() error = %v, want side-specific reservation error", err)
			}
		})
	}
}

func TestMarketOrderCannotOpen(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "market-not-open",
		Side: model.OrderSideBuy, Type: model.OrderTypeMarket, Status: model.OrderStatusReserved, Quantity: 2, Version: 1}
	seedFakeOrder(store, order)
	if _, err := NewOrderService(store).TransitionOrder(context.Background(), order.UserID, order.ID, order.Version, model.OrderStatusOpen); !errors.Is(err, ErrMarketOrderActivationUnsupported) {
		t.Fatalf("TransitionOrder() error = %v, want market activation rejection", err)
	}
}

func TestTransitionOrderRetryForAlreadyOpenOrderIsIdempotent(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "open-transition-retry",
		Side: model.OrderSideBuy, Type: model.OrderTypeLimit, Status: model.OrderStatusOpen,
		Quantity: 2, ReservedCashPaise: 2000, Version: 3}
	acceptedAt := time.Now().UTC()
	order.AcceptedAt = &acceptedAt
	seedFakeOrder(store, order)
	result, err := NewOrderService(store).TransitionOrder(context.Background(), order.UserID, order.ID, 2, model.OrderStatusOpen)
	if err != nil || result.Status != model.OrderStatusOpen || result.Version != order.Version {
		t.Fatalf("retry open transition = %+v, error=%v", result, err)
	}
}

func TestTransitionOrderRejectsExpiredOrderActivation(t *testing.T) {
	for _, transition := range []struct {
		from model.OrderStatus
		to   model.OrderStatus
	}{
		{from: model.OrderStatusPending, to: model.OrderStatusReserved},
		{from: model.OrderStatusReserved, to: model.OrderStatusOpen},
	} {
		t.Run(string(transition.to), func(t *testing.T) {
			store := newFakeOrderStore()
			order := &model.Order{
				ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "transition-expired-" + string(transition.to),
				Status: transition.from, Quantity: 3, Version: 1,
				ExpireAt: timePointer(time.Now().UTC().Add(-time.Second)),
			}
			if transition.to == model.OrderStatusOpen {
				order.Type, order.Side, order.ReservedCashPaise = model.OrderTypeLimit, model.OrderSideBuy, 1
			}
			seedFakeOrder(store, order)
			if _, err := NewOrderService(store).TransitionOrder(
				context.Background(), order.UserID, order.ID, order.Version, transition.to,
			); !errors.Is(err, ErrOrderExpired) {
				t.Fatalf("TransitionOrder() error = %v, want ErrOrderExpired", err)
			}
		})
	}
}

func TestTransitionOrderRejectsInvalidAndTerminalTransitions(t *testing.T) {
	transitions := []struct {
		from model.OrderStatus
		to   model.OrderStatus
	}{
		{model.OrderStatusPending, model.OrderStatusFilled},
		{model.OrderStatusFilled, model.OrderStatusOpen},
		{model.OrderStatusCancelled, model.OrderStatusOpen},
		{model.OrderStatusExpired, model.OrderStatusOpen},
		{model.OrderStatusCancelled, model.OrderStatusPending},
		{model.OrderStatusRejected, model.OrderStatusFilled},
	}
	for _, transition := range transitions {
		t.Run(string(transition.from)+"_to_"+string(transition.to), func(t *testing.T) {
			store := newFakeOrderStore()
			order := &model.Order{
				ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "invalid-transition-" + string(transition.from) + string(transition.to),
				Status: transition.from, Version: 1,
			}
			seedFakeOrder(store, order)
			if _, err := NewOrderService(store).TransitionOrder(context.Background(), order.UserID, order.ID, 1, transition.to); !errors.Is(err, model.ErrInvalidOrderStatusTransition) {
				t.Fatalf("TransitionOrder() error = %v, want invalid transition error", err)
			}
		})
	}
}

func TestTransitionOrderDetectsVersionConflict(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "transition-version-race",
		Status: model.OrderStatusPending, Version: 3,
	}
	seedFakeOrder(store, order)
	concurrent := *order
	concurrent.Status = model.OrderStatusReserved
	concurrent.Version++
	store.transitionConflictOrder = &concurrent

	if _, err := NewOrderService(store).TransitionOrder(context.Background(), order.UserID, order.ID, order.Version, model.OrderStatusReserved); !errors.Is(err, ErrOrderTransitionConflict) {
		t.Fatalf("TransitionOrder() error = %v, want ErrOrderTransitionConflict", err)
	}
	current, err := store.GetOrderByUserID(context.Background(), order.ID, order.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != model.OrderStatusReserved || current.Version != order.Version+1 {
		t.Fatalf("concurrent transition was overwritten: %+v", current)
	}
}

func TestTransitionOrderRepositoryError(t *testing.T) {
	store := newFakeOrderStore()
	order := &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: "transition-error",
		Status: model.OrderStatusPending, Version: 1,
	}
	seedFakeOrder(store, order)
	store.transitionErr = errors.New("update failed")
	if _, err := NewOrderService(store).TransitionOrder(context.Background(), order.UserID, order.ID, order.Version, model.OrderStatusReserved); err == nil || !errors.Is(err, store.transitionErr) {
		t.Fatalf("TransitionOrder() error = %v, want wrapped repository error", err)
	}
}

func openExecutionOrder(quantity int64) *model.Order {
	return &model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: uuid.NewString(),
		Symbol: "INFY", Side: model.OrderSideBuy, Type: model.OrderTypeMarket,
		Status: model.OrderStatusOpen, Quantity: quantity, Version: 1,
	}
}

func TestRecordExecutionFullFill(t *testing.T) {
	store := newFakeOrderStore()
	order := openExecutionOrder(10)
	seedFakeOrder(store, order)

	result, err := NewOrderService(store).RecordExecution(context.Background(), RecordExecutionRequest{
		UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-full-1", Quantity: 10, PricePaise: 12500,
	})
	if err != nil {
		t.Fatalf("RecordExecution() error = %v", err)
	}
	if result.Status != model.OrderStatusFilled || result.FilledQuantity != 10 || result.Version != 2 || result.ClosedAt == nil {
		t.Fatalf("unexpected full fill result: %+v", result)
	}
	if result.AverageFillPricePaise == nil || *result.AverageFillPricePaise != 12500 || len(store.fills) != 1 {
		t.Fatalf("fill average or history incorrect: order=%+v fills=%d", result, len(store.fills))
	}
}

func TestRecordExecutionPartialFill(t *testing.T) {
	store := newFakeOrderStore()
	order := openExecutionOrder(10)
	seedFakeOrder(store, order)
	databaseTime := time.Date(2026, time.January, 5, 10, 0, 0, 0, time.UTC)
	store.recordFillAt = databaseTime

	result, err := NewOrderService(store).RecordExecution(context.Background(), RecordExecutionRequest{
		UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-partial-1", Quantity: 4, PricePaise: 20001,
	})
	if err != nil {
		t.Fatalf("RecordExecution() error = %v", err)
	}
	if result.Status != model.OrderStatusPartiallyFilled || result.FilledQuantity != 4 || result.AverageFillPricePaise == nil || *result.AverageFillPricePaise != 20001 {
		t.Fatalf("unexpected partial fill result: %+v", result)
	}
	if fill := store.fills["exec-partial-1"]; !fill.ExecutedAt.Equal(databaseTime) || !result.UpdatedAt.Equal(databaseTime) {
		t.Fatalf("fill/order timestamps did not use repository time: fill=%s order=%s want=%s", fill.ExecutedAt, result.UpdatedAt, databaseTime)
	}
}

func TestRecordExecutionMultiplePartialFillsAndExactWeightedAverage(t *testing.T) {
	store := newFakeOrderStore()
	order := openExecutionOrder(3)
	seedFakeOrder(store, order)
	service := NewOrderService(store)

	prices := []int64{100, 101, 100}
	for i, price := range prices {
		result, err := service.RecordExecution(context.Background(), RecordExecutionRequest{
			UserID: order.UserID, OrderID: order.ID, ExecutionID: fmt.Sprintf("exec-multi-%d", i+1), Quantity: 1, PricePaise: price,
		})
		if err != nil {
			t.Fatalf("fill %d: RecordExecution() error = %v", i+1, err)
		}
		if i < 2 && result.Status != model.OrderStatusPartiallyFilled {
			t.Fatalf("fill %d status = %s, want PARTIALLY_FILLED", i+1, result.Status)
		}
		if i == 2 && result.Status != model.OrderStatusFilled {
			t.Fatalf("final status = %s, want FILLED", result.Status)
		}
	}
	finalOrder, err := store.GetOrderByUserID(context.Background(), order.ID, order.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if finalOrder.FilledQuantity != 3 || finalOrder.AverageFillPricePaise == nil || *finalOrder.AverageFillPricePaise != 100 {
		t.Fatalf("exact average from all fills = %+v, want filled=3 average=100", finalOrder)
	}
}

func TestRecordExecutionDuplicateIsIdempotent(t *testing.T) {
	store := newFakeOrderStore()
	order := openExecutionOrder(3)
	seedFakeOrder(store, order)
	service := NewOrderService(store)
	request := RecordExecutionRequest{
		UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-duplicate", Quantity: 3, PricePaise: 9000,
	}

	first, err := service.RecordExecution(context.Background(), request)
	if err != nil {
		t.Fatalf("first RecordExecution() error = %v", err)
	}
	second, err := service.RecordExecution(context.Background(), request)
	if err != nil {
		t.Fatalf("duplicate RecordExecution() error = %v", err)
	}
	if first.Version != second.Version || second.Status != model.OrderStatusFilled || second.FilledQuantity != 3 || len(store.fills) != 1 {
		t.Fatalf("duplicate execution changed order or history: first=%+v second=%+v fills=%d", first, second, len(store.fills))
	}

	request.Quantity++
	if _, err := service.RecordExecution(context.Background(), request); !errors.Is(err, ErrExecutionIDConflict) {
		t.Fatalf("execution ID reuse error = %v, want ErrExecutionIDConflict", err)
	}
}

func TestRecordExecutionRejectsInvalidQuantityAndPrice(t *testing.T) {
	store := newFakeOrderStore()
	order := openExecutionOrder(10)
	seedFakeOrder(store, order)
	service := NewOrderService(store)
	for _, request := range []RecordExecutionRequest{
		{UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-zero-qty", Quantity: 0, PricePaise: 100},
		{UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-negative-qty", Quantity: -1, PricePaise: 100},
		{UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-zero-price", Quantity: 1, PricePaise: 0},
		{UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-negative-price", Quantity: 1, PricePaise: -1},
	} {
		if _, err := service.RecordExecution(context.Background(), request); !errors.Is(err, ErrInvalidExecution) {
			t.Errorf("RecordExecution(%+v) error = %v, want ErrInvalidExecution", request, err)
		}
	}
}

func TestRecordExecutionRejectsInvalidIDAndStatus(t *testing.T) {
	store := newFakeOrderStore()
	order := openExecutionOrder(10)
	seedFakeOrder(store, order)
	service := NewOrderService(store)
	missingRequest := RecordExecutionRequest{
		UserID: uuid.New(), OrderID: uuid.New(), ExecutionID: "exec-order-missing", Quantity: 1, PricePaise: 100,
	}
	if _, err := service.RecordExecution(context.Background(), missingRequest); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("missing order error = %v, want ErrOrderNotFound", err)
	}

	base := RecordExecutionRequest{UserID: order.UserID, OrderID: order.ID, ExecutionID: "bad execution ID", Quantity: 1, PricePaise: 100}
	if _, err := service.RecordExecution(context.Background(), base); !errors.Is(err, ErrInvalidExecution) {
		t.Fatalf("invalid execution ID error = %v", err)
	}

	order.Status = model.OrderStatusPending
	seedFakeOrder(store, order)
	base.ExecutionID = "exec-pending"
	if _, err := service.RecordExecution(context.Background(), base); !errors.Is(err, ErrOrderNotExecutable) {
		t.Fatalf("pending order error = %v, want ErrOrderNotExecutable", err)
	}
}

func TestRecordExecutionRejectsExceedingRemainingQuantity(t *testing.T) {
	store := newFakeOrderStore()
	order := openExecutionOrder(5)
	seedFakeOrder(store, order)
	service := NewOrderService(store)
	request := RecordExecutionRequest{UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-too-large", Quantity: 6, PricePaise: 100}
	if _, err := service.RecordExecution(context.Background(), request); !errors.Is(err, ErrInvalidExecution) {
		t.Fatalf("excess execution error = %v, want ErrInvalidExecution", err)
	}
	if len(store.fills) != 0 {
		t.Fatal("excess execution was recorded")
	}
}

func TestRecordExecutionExpiryValidation(t *testing.T) {
	t.Run("expired OPEN order", func(t *testing.T) {
		now := time.Now().UTC()
		order := openExecutionOrder(5)
		order.ExpireAt = timePointer(now.Add(-time.Second))
		store := newFakeOrderStore()
		seedFakeOrder(store, order)
		_, err := NewOrderService(store).RecordExecution(context.Background(), RecordExecutionRequest{
			UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-expired-open", Quantity: 1, PricePaise: 100,
		})
		if !errors.Is(err, ErrOrderExpired) {
			t.Fatalf("expired OPEN execution error = %v, want ErrOrderExpired", err)
		}
		if len(store.fills) != 0 {
			t.Fatal("expired OPEN order created a fill")
		}
	})

	t.Run("expired PARTIALLY_FILLED order", func(t *testing.T) {
		now := time.Now().UTC()
		order := openExecutionOrder(5)
		order.Status = model.OrderStatusPartiallyFilled
		order.FilledQuantity = 2
		order.ExpireAt = timePointer(now.Add(-time.Second))
		store := newFakeOrderStore()
		seedFakeOrder(store, order)
		_, err := NewOrderService(store).RecordExecution(context.Background(), RecordExecutionRequest{
			UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-expired-partial", Quantity: 1, PricePaise: 100,
		})
		if !errors.Is(err, ErrOrderExpired) {
			t.Fatalf("expired PARTIALLY_FILLED execution error = %v, want ErrOrderExpired", err)
		}
		if len(store.fills) != 0 {
			t.Fatal("expired PARTIALLY_FILLED order created a fill")
		}
	})

	t.Run("future expiry accepts execution", func(t *testing.T) {
		order := openExecutionOrder(5)
		order.ExpireAt = timePointer(time.Now().UTC().Add(time.Hour))
		store := newFakeOrderStore()
		seedFakeOrder(store, order)
		if _, err := NewOrderService(store).RecordExecution(context.Background(), RecordExecutionRequest{
			UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-before-expiry", Quantity: 1, PricePaise: 100,
		}); err != nil {
			t.Fatalf("valid non-expired execution error = %v", err)
		}
		if len(store.fills) != 1 {
			t.Fatalf("valid execution created %d fills, want 1", len(store.fills))
		}
	})

	t.Run("nil expiry accepts GTC execution", func(t *testing.T) {
		order := openExecutionOrder(5)
		order.ExpireAt = nil
		store := newFakeOrderStore()
		seedFakeOrder(store, order)
		if _, err := NewOrderService(store).RecordExecution(context.Background(), RecordExecutionRequest{
			UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-gtc-no-expiry", Quantity: 1, PricePaise: 100,
		}); err != nil {
			t.Fatalf("GTC execution error = %v", err)
		}
	})

	t.Run("expiry boundary is exclusive", func(t *testing.T) {
		boundary := time.Date(2026, time.January, 5, 10, 0, 0, 0, time.UTC)
		order := openExecutionOrder(5)
		order.ExpireAt = timePointer(boundary)
		store := newFakeOrderStore()
		store.recordFillAt = boundary
		seedFakeOrder(store, order)
		_, err := NewOrderService(store).RecordExecution(context.Background(), RecordExecutionRequest{
			UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-at-expiry", Quantity: 1, PricePaise: 100,
		})
		if !errors.Is(err, ErrOrderExpired) {
			t.Fatalf("execution exactly at expiry error = %v, want ErrOrderExpired", err)
		}
		if len(store.fills) != 0 {
			t.Fatal("execution at expiry boundary created a fill")
		}
	})
}

func TestRecordExecutionEnforcesLimitPriceAndSide(t *testing.T) {
	store := newFakeOrderStore()
	limit := int64(1000)
	order := openExecutionOrder(5)
	order.Type = model.OrderTypeLimit
	order.LimitPricePaise = &limit
	seedFakeOrder(store, order)
	service := NewOrderService(store)
	request := RecordExecutionRequest{UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-over-buy-limit", Quantity: 1, PricePaise: 1001}
	if _, err := service.RecordExecution(context.Background(), request); !errors.Is(err, ErrInvalidExecution) {
		t.Fatalf("BUY limit violation error = %v", err)
	}
	order.Side = model.OrderSideSell
	seedFakeOrder(store, order)
	request.ExecutionID = "exec-under-sell-limit"
	request.PricePaise = 999
	if _, err := service.RecordExecution(context.Background(), request); !errors.Is(err, ErrInvalidExecution) {
		t.Fatalf("SELL limit violation error = %v", err)
	}
}

func TestRecordExecutionConcurrentAttemptsCannotOverfill(t *testing.T) {
	store := newFakeOrderStore()
	order := openExecutionOrder(10)
	seedFakeOrder(store, order)
	service := NewOrderService(store)
	start := make(chan struct{})
	type result struct {
		order *model.Order
		err   error
	}
	results := make(chan result, 2)
	for i := range 2 {
		go func(i int) {
			<-start
			updated, err := service.RecordExecution(context.Background(), RecordExecutionRequest{
				UserID: order.UserID, OrderID: order.ID,
				ExecutionID: fmt.Sprintf("exec-race-%d", i), Quantity: 7, PricePaise: 100,
			})
			results <- result{order: updated, err: err}
		}(i)
	}
	close(start)

	successes, failures := 0, 0
	for range 2 {
		got := <-results
		if got.err == nil {
			successes++
		} else if errors.Is(got.err, ErrInvalidExecution) {
			failures++
		} else {
			t.Fatalf("unexpected concurrent execution error: %v", got.err)
		}
	}
	if successes != 1 || failures != 1 || len(store.fills) != 1 {
		t.Fatalf("successes=%d failures=%d fills=%d, want 1/1/1", successes, failures, len(store.fills))
	}
	current, err := store.GetOrderByUserID(context.Background(), order.ID, order.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if current.FilledQuantity != 7 {
		t.Fatalf("concurrent fills overfilled order: %d", current.FilledQuantity)
	}
}

func TestRecordExecutionTransactionFailureLeavesStateUnchanged(t *testing.T) {
	store := newFakeOrderStore()
	order := openExecutionOrder(5)
	seedFakeOrder(store, order)
	store.recordFillErr = errors.New("simulated transaction failure")
	_, err := NewOrderService(store).RecordExecution(context.Background(), RecordExecutionRequest{
		UserID: order.UserID, OrderID: order.ID, ExecutionID: "exec-db-failure", Quantity: 2, PricePaise: 100,
	})
	if err == nil || !errors.Is(err, store.recordFillErr) {
		t.Fatalf("RecordExecution() error = %v, want transaction error", err)
	}
	current, getErr := store.GetOrderByUserID(context.Background(), order.ID, order.UserID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if current.FilledQuantity != 0 || current.Version != order.Version || len(store.fills) != 0 {
		t.Fatalf("failed transaction changed order or fill history: order=%+v fills=%d", current, len(store.fills))
	}
}

func TestGetOrder(t *testing.T) {
	store := newFakeOrderStore()
	service := NewOrderService(store)
	request := validCreateOrderRequest()
	created, err := service.CreateOrder(context.Background(), request)
	if err != nil {
		t.Fatalf("CreateOrder() error = %v", err)
	}

	got, err := service.GetOrder(context.Background(), request.UserID, created.ID)
	if err != nil {
		t.Fatalf("GetOrder() error = %v", err)
	}
	if got.ID != created.ID || got.UserID != request.UserID {
		t.Fatalf("GetOrder() returned unexpected order: %+v", got)
	}
}

func TestGetOrderRejectsInvalidUUIDs(t *testing.T) {
	service := NewOrderService(newFakeOrderStore())
	validID := uuid.New()
	tests := []struct {
		name    string
		userID  uuid.UUID
		orderID uuid.UUID
	}{
		{name: "nil user ID", userID: uuid.Nil, orderID: validID},
		{name: "nil order ID", userID: validID, orderID: uuid.Nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := service.GetOrder(context.Background(), test.userID, test.orderID); !errors.Is(err, ErrInvalidOrderInput) {
				t.Fatalf("GetOrder() error = %v, want ErrInvalidOrderInput", err)
			}
		})
	}
}

func TestGetOrderNotFoundAndUserIsolation(t *testing.T) {
	store := newFakeOrderStore()
	service := NewOrderService(store)
	userID := uuid.New()
	otherUserID := uuid.New()
	order := &model.Order{ID: uuid.New(), UserID: userID}
	store.orders[fakeStoreKey(userID, "owned")] = order

	if _, err := service.GetOrder(context.Background(), userID, uuid.New()); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("missing order error = %v, want ErrOrderNotFound", err)
	}
	if _, err := service.GetOrder(context.Background(), otherUserID, order.ID); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("other user's order error = %v, want ErrOrderNotFound", err)
	}
}

func TestGetOrderRepositoryError(t *testing.T) {
	store := newFakeOrderStore()
	store.getOrderErr = errors.New("database unavailable")
	_, err := NewOrderService(store).GetOrder(context.Background(), uuid.New(), uuid.New())
	if err == nil || !errors.Is(err, store.getOrderErr) {
		t.Fatalf("GetOrder() error = %v, want wrapped repository error", err)
	}
}

func TestGetOrderHistoryForwardsFilters(t *testing.T) {
	store := newFakeOrderStore()
	service := NewOrderService(store)
	userID := uuid.New()
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 1, 8, 23, 59, 59, 0, time.UTC)
	store.historyResult = []model.Order{{ID: uuid.New(), UserID: userID}}
	filter := GetOrderHistoryRequest{
		Status:    model.OrderStatusPartiallyFilled,
		Symbol:    "INFY",
		Side:      model.OrderSideSell,
		Type:      model.OrderTypeLimit,
		StartDate: &start,
		EndDate:   &end,
		Limit:     37,
		Offset:    12,
	}

	orders, err := service.GetOrderHistory(context.Background(), userID, filter)
	if err != nil {
		t.Fatalf("GetOrderHistory() error = %v", err)
	}
	if len(orders) != 1 || orders[0].UserID != userID || store.historyUserID != userID {
		t.Fatalf("unexpected user-scoped history result: orders=%+v user=%s", orders, store.historyUserID)
	}
	got := store.historyFilter
	if got.Status != filter.Status || got.Symbol != filter.Symbol || got.Side != filter.Side || got.Type != filter.Type ||
		got.StartDate == nil || !got.StartDate.Equal(start) || got.EndDate == nil || !got.EndDate.Equal(end) ||
		got.Limit != filter.Limit || got.Offset != filter.Offset {
		t.Fatalf("repository received unexpected filters: %+v", got)
	}
}

func TestGetOrderHistoryAcceptsAllSupportedStatuses(t *testing.T) {
	statuses := []model.OrderStatus{
		model.OrderStatusPending,
		model.OrderStatusReserved,
		model.OrderStatusOpen,
		model.OrderStatusPartiallyFilled,
		model.OrderStatusFilled,
		model.OrderStatusCancelled,
		model.OrderStatusRejected,
		model.OrderStatusExpired,
	}
	for _, status := range statuses {
		t.Run(string(status), func(t *testing.T) {
			store := newFakeOrderStore()
			_, err := NewOrderService(store).GetOrderHistory(
				context.Background(),
				uuid.New(),
				GetOrderHistoryRequest{Status: status},
			)
			if err != nil {
				t.Fatalf("GetOrderHistory(status=%s) error = %v", status, err)
			}
			if store.historyFilter.Status != status {
				t.Fatalf("repository status = %s, want %s", store.historyFilter.Status, status)
			}
		})
	}
}

func TestGetOrderHistoryPaginationDefaultsAndMaximum(t *testing.T) {
	service := NewOrderService(newFakeOrderStore())
	userID := uuid.New()

	if _, err := service.GetOrderHistory(context.Background(), userID, GetOrderHistoryRequest{}); err != nil {
		t.Fatalf("default pagination request error = %v", err)
	}
	if got := service.orders.(*fakeOrderStore).historyFilter; got.Limit != defaultOrderHistoryLimit || got.Offset != 0 {
		t.Fatalf("default pagination = limit %d offset %d", got.Limit, got.Offset)
	}

	if _, err := service.GetOrderHistory(context.Background(), userID, GetOrderHistoryRequest{Limit: 500}); err != nil {
		t.Fatalf("maximum pagination request error = %v", err)
	}
	if got := service.orders.(*fakeOrderStore).historyFilter; got.Limit != maxOrderHistoryLimit {
		t.Fatalf("maximum limit = %d, want %d", got.Limit, maxOrderHistoryLimit)
	}
}

func TestGetOrderHistoryValidatesFilters(t *testing.T) {
	start := time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 1, 8, 23, 59, 59, 0, time.UTC)
	tests := []struct {
		name   string
		filter GetOrderHistoryRequest
	}{
		{name: "invalid status", filter: GetOrderHistoryRequest{Status: "UNKNOWN"}},
		{name: "invalid symbol", filter: GetOrderHistoryRequest{Symbol: "bad symbol"}},
		{name: "invalid side", filter: GetOrderHistoryRequest{Side: "HOLD"}},
		{name: "invalid type", filter: GetOrderHistoryRequest{Type: "STOP"}},
		{name: "end before start", filter: GetOrderHistoryRequest{StartDate: &start, EndDate: &end}},
		{name: "negative limit", filter: GetOrderHistoryRequest{Limit: -1}},
		{name: "negative offset", filter: GetOrderHistoryRequest{Offset: -1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := newFakeOrderStore()
			_, err := NewOrderService(store).GetOrderHistory(context.Background(), uuid.New(), test.filter)
			if !errors.Is(err, ErrInvalidOrderHistory) {
				t.Fatalf("GetOrderHistory() error = %v, want ErrInvalidOrderHistory", err)
			}
			if store.historyUserID != uuid.Nil {
				t.Fatal("invalid filters reached repository")
			}
		})
	}
}

func TestGetOrderHistoryRepositoryError(t *testing.T) {
	store := newFakeOrderStore()
	store.historyErr = errors.New("query failed")
	_, err := NewOrderService(store).GetOrderHistory(context.Background(), uuid.New(), GetOrderHistoryRequest{})
	if err == nil || !errors.Is(err, store.historyErr) {
		t.Fatalf("GetOrderHistory() error = %v, want wrapped repository error", err)
	}
}

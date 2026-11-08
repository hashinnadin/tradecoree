package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
	"gorm.io/gorm"
)

type fakeOrderStore struct {
	mu            sync.Mutex
	orders        map[string]*model.Order
	createErr     error
	lookupErr     error
	lookupBarrier chan struct{}
	lookupReady   chan struct{}
	lookupCalls   int
}

func newFakeOrderStore() *fakeOrderStore {
	return &fakeOrderStore{orders: make(map[string]*model.Order)}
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
	if order.Status != model.OrderStatusPending || order.Version != 1 {
		t.Fatalf("unexpected initial status/version: %s/%d", order.Status, order.Version)
	}
	if order.FilledQuantity != 0 || order.ReservedCashPaise != 0 || order.ReservedQuantity != 0 {
		t.Fatalf("unexpected initial fill/reservation values: %+v", order)
	}
	if order.ID == uuid.Nil || order.RequestHash == "" || order.AverageFillPricePaise != nil || order.RejectCode != nil {
		t.Fatalf("unexpected initial order values: %+v", order)
	}
}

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

package service

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	repository "github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	model "github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/domain/matching/partition"
)

type matchedExecutionStoreStub struct {
	buy, sell     model.Order
	buyFills      []model.Fill
	sellFills     []model.Fill
	called        bool
	resultCreated bool
	result        *model.RecordedMatch
}

func (s *matchedExecutionStoreStub) RecordMatch(
	_ context.Context,
	event *model.ExecutionEvent,
	_ model.ExecutionPartitionClaim,
	update out.MatchOrderUpdater,
) (*model.RecordedMatch, error) {
	s.called = true
	buy, sell := s.buy, s.sell
	if err := update(&buy, &sell, s.buyFills, s.sellFills, time.Now().UTC()); err != nil {
		return nil, err
	}
	if s.result != nil {
		return s.result, nil
	}
	return &model.RecordedMatch{Event: *event, BuyOrder: buy, SellOrder: sell, Created: s.resultCreated}, nil
}

func TestExecutionServiceRecordsBothOrderLegs(t *testing.T) {
	store := validMatchedExecutionStore()
	service := NewExecutionService(store)
	result, err := service.RecordMatch(context.Background(), recordMatchRequest(store))
	if err != nil {
		t.Fatalf("RecordMatch() error = %v", err)
	}
	if !store.called || result.Event.NotionalPaise != 5000 {
		t.Fatalf("store called=%v event=%+v; want notional 5000", store.called, result.Event)
	}
	if result.BuyOrder.FilledQuantity != 5 || result.SellOrder.FilledQuantity != 5 ||
		result.BuyOrder.Status != model.OrderStatusPartiallyFilled || result.SellOrder.Status != model.OrderStatusPartiallyFilled {
		t.Fatalf("recorded order legs = BUY %+v, SELL %+v", result.BuyOrder, result.SellOrder)
	}
}

func TestExecutionServiceEnforcesLimitsAndPartialFillAverage(t *testing.T) {
	store := validMatchedExecutionStore()
	store.buy.Status, store.sell.Status = model.OrderStatusPartiallyFilled, model.OrderStatusPartiallyFilled
	store.buy.FilledQuantity, store.sell.FilledQuantity = 3, 3
	buyAverage, sellAverage := int64(900), int64(900)
	store.buy.AverageFillPricePaise, store.sell.AverageFillPricePaise = &buyAverage, &sellAverage
	store.buyFills = []model.Fill{{OrderID: store.buy.ID, Quantity: 3, PricePaise: 900}}
	store.sellFills = []model.Fill{{OrderID: store.sell.ID, Quantity: 3, PricePaise: 900}}

	request := recordMatchRequest(store)
	request.Quantity, request.PricePaise = 2, 1000
	result, err := NewExecutionService(store).RecordMatch(context.Background(), request)
	if err != nil {
		t.Fatalf("RecordMatch() error = %v", err)
	}
	if result.BuyOrder.FilledQuantity != 5 || result.SellOrder.FilledQuantity != 5 ||
		*result.BuyOrder.AverageFillPricePaise != 940 || *result.SellOrder.AverageFillPricePaise != 940 {
		t.Fatalf("weighted order legs = BUY %+v, SELL %+v; want quantity 5 and average 940", result.BuyOrder, result.SellOrder)
	}

	request.PricePaise = 1200
	invalidStore := validMatchedExecutionStore()
	request.ExecutionID, request.BuyOrderID, request.SellOrderID = uuid.New(), invalidStore.buy.ID, invalidStore.sell.ID
	if _, err := NewExecutionService(invalidStore).RecordMatch(context.Background(), request); !errors.Is(err, ErrInvalidExecution) {
		t.Fatalf("limit-violating execution error = %v, want ErrInvalidExecution", err)
	}
}

func TestExecutionServiceRejectsInvalidRequestBeforeStore(t *testing.T) {
	for _, request := range []RecordMatchRequest{
		{Symbol: "INFY", BuyOrderID: uuid.New(), SellOrderID: uuid.New(), Quantity: 1, PricePaise: 1},
		{ExecutionID: uuid.New(), Symbol: " ", BuyOrderID: uuid.New(), SellOrderID: uuid.New(), Quantity: 1, PricePaise: 1},
		{ExecutionID: uuid.New(), Symbol: "INFY", BuyOrderID: uuid.New(), SellOrderID: uuid.New(), Quantity: 2, PricePaise: math.MaxInt64},
	} {
		store := validMatchedExecutionStore()
		if _, err := NewExecutionService(store).RecordMatch(context.Background(), request); !errors.Is(err, ErrInvalidExecution) {
			t.Errorf("RecordMatch(%+v) error = %v, want ErrInvalidExecution", request, err)
		}
		if store.called {
			t.Error("invalid request reached persistence")
		}
	}
}

func TestExecutionServiceRejectsWrongOrderPair(t *testing.T) {
	store := validMatchedExecutionStore()
	store.sell.Side = model.OrderSideBuy
	if _, err := NewExecutionService(store).RecordMatch(context.Background(), recordMatchRequest(store)); !errors.Is(err, ErrInvalidExecution) {
		t.Fatalf("wrong order side error = %v, want ErrInvalidExecution", err)
	}
}

func TestExecutionServiceRejectsPartitionMismatchBeforeStore(t *testing.T) {
	store := validMatchedExecutionStore()
	request := recordMatchRequest(store)
	request.PartitionClaim.PartitionID = (request.PartitionClaim.PartitionID + 1) % partition.DefaultPartitionCount
	if _, err := NewExecutionService(store).RecordMatch(context.Background(), request); !errors.Is(err, repository.ErrExecutionPartitionMismatch) {
		t.Fatalf("partition mismatch error = %v, want ErrExecutionPartitionMismatch", err)
	}
	if store.called {
		t.Fatal("partition mismatch reached execution persistence")
	}
}

func validMatchedExecutionStore() *matchedExecutionStoreStub {
	buyLimit, sellLimit := int64(1100), int64(900)
	return &matchedExecutionStoreStub{
		buy: model.Order{ID: uuid.New(), UserID: uuid.New(), Symbol: "INFY", Side: model.OrderSideBuy,
			Type: model.OrderTypeLimit, Status: model.OrderStatusOpen, Quantity: 10, Version: 1, LimitPricePaise: &buyLimit},
		sell: model.Order{ID: uuid.New(), UserID: uuid.New(), Symbol: "INFY", Side: model.OrderSideSell,
			Type: model.OrderTypeLimit, Status: model.OrderStatusOpen, Quantity: 10, Version: 1, LimitPricePaise: &sellLimit},
		resultCreated: true,
	}
}

func recordMatchRequest(store *matchedExecutionStoreStub) RecordMatchRequest {
	mapper := partition.NewDefaultMapper()
	partitionID, _ := mapper.PartitionID("INFY")
	return RecordMatchRequest{
		ExecutionID: uuid.New(), Symbol: " infy ", BuyOrderID: store.buy.ID, SellOrderID: store.sell.ID,
		PartitionClaim: model.ExecutionPartitionClaim{PartitionID: partitionID, OwnerID: "execution-test", FencingToken: 1},
		Quantity:       5, PricePaise: 1000,
	}
}

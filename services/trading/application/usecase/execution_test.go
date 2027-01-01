package usecase

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/domain/matching/partition"
)

type executionRepositoryFake struct {
	called    bool
	buy, sell domain.Order
}

func (f *executionRepositoryFake) RecordMatch(_ context.Context, event *domain.ExecutionEvent, claim domain.ExecutionPartitionClaim, update out.MatchOrderUpdater) (*domain.RecordedMatch, error) {
	f.called = true
	if err := update(&f.buy, &f.sell, nil, nil, time.Now().UTC()); err != nil {
		return nil, err
	}
	return &domain.RecordedMatch{Event: *event, BuyOrder: f.buy, SellOrder: f.sell, Created: true}, nil
}

func TestRecordMatchUseCaseValidatesPartitionAndUpdatesBothLegs(t *testing.T) {
	mapper := partition.NewDefaultMapper()
	partitionID, err := mapper.PartitionID("INFY")
	if err != nil {
		t.Fatal(err)
	}
	buyLimit, sellLimit := int64(1100), int64(900)
	store := &executionRepositoryFake{
		buy:  domain.Order{ID: uuid.New(), UserID: uuid.New(), Symbol: "INFY", Side: domain.OrderSideBuy, Type: domain.OrderTypeLimit, Status: domain.OrderStatusOpen, Quantity: 10, Version: 1, LimitPricePaise: &buyLimit},
		sell: domain.Order{ID: uuid.New(), UserID: uuid.New(), Symbol: "INFY", Side: domain.OrderSideSell, Type: domain.OrderTypeLimit, Status: domain.OrderStatusOpen, Quantity: 10, Version: 1, LimitPricePaise: &sellLimit},
	}
	service := NewExecutionUseCase(store, mapper)
	result, err := service.RecordMatch(context.Background(), RecordMatchRequest{
		ExecutionID: uuid.New(), Symbol: " infy ", PartitionClaim: domain.ExecutionPartitionClaim{PartitionID: partitionID, OwnerID: "worker-1", FencingToken: 1},
		BuyOrderID: store.buy.ID, SellOrderID: store.sell.ID, Quantity: 3, PricePaise: 1000,
	})
	if err != nil {
		t.Fatalf("RecordMatch() error = %v", err)
	}
	if !store.called || !result.Created || result.Event.NotionalPaise != 3000 || result.BuyOrder.FilledQuantity != 3 || result.SellOrder.FilledQuantity != 3 {
		t.Fatalf("unexpected durable-match result: called=%v result=%+v", store.called, result)
	}
	wrong := RecordMatchRequest{ExecutionID: uuid.New(), Symbol: "INFY", PartitionClaim: domain.ExecutionPartitionClaim{PartitionID: (partitionID + 1) % partition.DefaultPartitionCount, OwnerID: "worker-1", FencingToken: 1}, BuyOrderID: store.buy.ID, SellOrderID: store.sell.ID, Quantity: 1, PricePaise: 1000}
	store.called = false
	if _, err := service.RecordMatch(context.Background(), wrong); err != domain.ErrExecutionPartitionMismatch {
		t.Fatalf("partition mismatch error = %v", err)
	}
	if store.called {
		t.Fatal("partition mismatch reached execution persistence")
	}
}

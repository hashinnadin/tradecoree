package service

import (
	"context"
	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/application/usecase"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/domain/matching/partition"

	repository "github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
)

type MatchedExecutionStore interface {
	RecordMatch(context.Context, *model.ExecutionEvent, model.ExecutionPartitionClaim, repository.MatchOrderUpdater) (*repository.RecordedMatch, error)
}

type ExecutionService struct {
	store   MatchedExecutionStore
	usecase *usecase.ExecutionUseCase
}

func NewExecutionService(store MatchedExecutionStore, mappers ...*partition.Mapper) *ExecutionService {
	return &ExecutionService{store: store, usecase: usecase.NewExecutionUseCase(repository.NewExecutionStoreAdapter(store), mappers...)}
}

type RecordMatchRequest struct {
	ExecutionID    uuid.UUID
	Symbol         string
	PartitionClaim model.ExecutionPartitionClaim
	BuyOrderID     uuid.UUID
	SellOrderID    uuid.UUID
	Quantity       int64
	PricePaise     int64
}

func (s *ExecutionService) RecordMatch(ctx context.Context, request RecordMatchRequest) (*repository.RecordedMatch, error) {
	result, err := s.usecase.RecordMatch(ctx, usecase.RecordMatchRequest{
		ExecutionID: request.ExecutionID, Symbol: request.Symbol, PartitionClaim: domain.ExecutionPartitionClaim(request.PartitionClaim),
		BuyOrderID: request.BuyOrderID, SellOrderID: request.SellOrderID, Quantity: request.Quantity, PricePaise: request.PricePaise,
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, nil
	}
	return &repository.RecordedMatch{
		Event:    model.ExecutionEvent{ID: result.Event.ID, Symbol: result.Event.Symbol, BuyOrderID: result.Event.BuyOrderID, SellOrderID: result.Event.SellOrderID, Quantity: result.Event.Quantity, PricePaise: result.Event.PricePaise, NotionalPaise: result.Event.NotionalPaise, ExecutedAt: result.Event.ExecutedAt, CreatedAt: result.Event.CreatedAt},
		BuyOrder: repository.ToPersistenceOrder(result.BuyOrder), SellOrder: repository.ToPersistenceOrder(result.SellOrder), Created: result.Created,
	}, nil
}

var _ = domain.ErrInvalidExecution

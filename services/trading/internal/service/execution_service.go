package service

import (
	"context"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/application/usecase"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/domain/matching/partition"
)

type MatchedExecutionStore interface{ out.ExecutionRepository }

type ExecutionService struct {
	usecase *usecase.ExecutionUseCase
}

func NewExecutionService(store MatchedExecutionStore, mappers ...*partition.Mapper) *ExecutionService {
	return &ExecutionService{usecase: usecase.NewExecutionUseCase(store, mappers...)}
}

type RecordMatchRequest struct {
	ExecutionID    uuid.UUID
	Symbol         string
	PartitionClaim domain.ExecutionPartitionClaim
	BuyOrderID     uuid.UUID
	SellOrderID    uuid.UUID
	Quantity       int64
	PricePaise     int64
}

func (s *ExecutionService) RecordMatch(ctx context.Context, request RecordMatchRequest) (*domain.RecordedMatch, error) {
	return s.usecase.RecordMatch(ctx, usecase.RecordMatchRequest{
		ExecutionID: request.ExecutionID, Symbol: request.Symbol, PartitionClaim: domain.ExecutionPartitionClaim(request.PartitionClaim),
		BuyOrderID: request.BuyOrderID, SellOrderID: request.SellOrderID, Quantity: request.Quantity, PricePaise: request.PricePaise,
	})
}

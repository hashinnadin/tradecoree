package service

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/internal/matching/partition"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
	"gorm.io/gorm"
)

type MatchedExecutionStore interface {
	RecordMatch(context.Context, *model.ExecutionEvent, model.ExecutionPartitionClaim, repository.MatchOrderUpdater) (*repository.RecordedMatch, error)
}

type ExecutionService struct {
	store           MatchedExecutionStore
	partitionMapper *partition.Mapper
}

func NewExecutionService(store MatchedExecutionStore, mappers ...*partition.Mapper) *ExecutionService {
	mapper := partition.NewDefaultMapper()
	if len(mappers) > 0 && mappers[0] != nil {
		mapper = mappers[0]
	}
	return &ExecutionService{store: store, partitionMapper: mapper}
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

// RecordMatch commits one canonical two-sided execution. The caller must
// generate ExecutionID once per match and reuse it for every retry.
func (s *ExecutionService) RecordMatch(ctx context.Context, request RecordMatchRequest) (*repository.RecordedMatch, error) {
	request.Symbol = strings.ToUpper(strings.TrimSpace(request.Symbol))
	if request.ExecutionID == uuid.Nil || request.BuyOrderID == uuid.Nil || request.SellOrderID == uuid.Nil ||
		request.BuyOrderID == request.SellOrderID || !validSymbolPattern.MatchString(request.Symbol) ||
		request.Quantity <= 0 || request.PricePaise <= 0 {
		return nil, fmt.Errorf("%w: valid execution, symbol, order IDs, quantity, and price are required", ErrInvalidExecution)
	}
	notional := new(big.Int).Mul(big.NewInt(request.Quantity), big.NewInt(request.PricePaise))
	if !notional.IsInt64() || notional.Sign() <= 0 {
		return nil, fmt.Errorf("%w: execution notional exceeds the supported paise range", ErrInvalidExecution)
	}
	if request.PartitionClaim.OwnerID == "" || request.PartitionClaim.FencingToken <= 0 || request.PartitionClaim.PartitionID < 0 {
		return nil, repository.ErrExecutionPartitionOwnershipLost
	}
	expectedPartition, err := s.partitionMapper.PartitionID(request.Symbol)
	if err != nil || expectedPartition != request.PartitionClaim.PartitionID {
		return nil, repository.ErrExecutionPartitionMismatch
	}
	event := &model.ExecutionEvent{
		ID: request.ExecutionID, Symbol: request.Symbol,
		BuyOrderID: request.BuyOrderID, SellOrderID: request.SellOrderID,
		Quantity: request.Quantity, PricePaise: request.PricePaise, NotionalPaise: notional.Int64(),
	}
	result, err := s.store.RecordMatch(ctx, event, request.PartitionClaim, func(
		buyOrder, sellOrder *model.Order,
		buyFills, sellFills []model.Fill,
		databaseNow time.Time,
	) error {
		if buyOrder.Side != model.OrderSideBuy || sellOrder.Side != model.OrderSideSell ||
			buyOrder.Symbol != request.Symbol || sellOrder.Symbol != request.Symbol {
			return fmt.Errorf("%w: execution orders must be a BUY and SELL for the requested symbol", ErrInvalidExecution)
		}
		for _, order := range []*model.Order{buyOrder, sellOrder} {
			if order.Status != model.OrderStatusOpen && order.Status != model.OrderStatusPartiallyFilled {
				return ErrOrderNotExecutable
			}
			if order.ExpireAt != nil && !databaseNow.Before(*order.ExpireAt) {
				return ErrOrderExpired
			}
			if order.Type != model.OrderTypeMarket && order.Type != model.OrderTypeLimit {
				return fmt.Errorf("%w: order type is invalid", ErrInvalidExecution)
			}
			if order.Type == model.OrderTypeLimit {
				if order.LimitPricePaise == nil || *order.LimitPricePaise <= 0 {
					return fmt.Errorf("%w: LIMIT order has no valid limit price", ErrInvalidExecution)
				}
				if (order.Side == model.OrderSideBuy && request.PricePaise > *order.LimitPricePaise) ||
					(order.Side == model.OrderSideSell && request.PricePaise < *order.LimitPricePaise) {
					return fmt.Errorf("%w: execution price violates an order limit", ErrInvalidExecution)
				}
			}
		}

		buyFilled, buyAverage, err := calculateWeightedAverageFillPrice(
			buyOrder.ID, buyOrder.FilledQuantity, buyOrder.AverageFillPricePaise,
			buyFills, request.Quantity, request.PricePaise, buyOrder.Quantity,
		)
		if err != nil {
			return err
		}
		sellFilled, sellAverage, err := calculateWeightedAverageFillPrice(
			sellOrder.ID, sellOrder.FilledQuantity, sellOrder.AverageFillPricePaise,
			sellFills, request.Quantity, request.PricePaise, sellOrder.Quantity,
		)
		if err != nil {
			return err
		}
		buyOrder.FilledQuantity, buyOrder.AverageFillPricePaise = buyFilled, &buyAverage
		sellOrder.FilledQuantity, sellOrder.AverageFillPricePaise = sellFilled, &sellAverage
		buyOrder.Status = fillStatus(buyFilled, buyOrder.Quantity)
		sellOrder.Status = fillStatus(sellFilled, sellOrder.Quantity)
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			return nil, ErrOrderNotFound
		case errors.Is(err, repository.ErrCanonicalExecutionConflict):
			return nil, ErrExecutionIDConflict
		default:
			return nil, fmt.Errorf("record matched execution: %w", err)
		}
	}
	return result, nil
}

func fillStatus(filled, quantity int64) model.OrderStatus {
	if filled == quantity {
		return model.OrderStatusFilled
	}
	return model.OrderStatusPartiallyFilled
}

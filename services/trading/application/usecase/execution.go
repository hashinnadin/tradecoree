package usecase

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	out "github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/domain/matching/partition"
)

type ExecutionUseCase struct {
	store           out.ExecutionRepository
	partitionMapper *partition.Mapper
}

func NewExecutionUseCase(store out.ExecutionRepository, mappers ...*partition.Mapper) *ExecutionUseCase {
	mapper := partition.NewDefaultMapper()
	if len(mappers) > 0 && mappers[0] != nil {
		mapper = mappers[0]
	}
	return &ExecutionUseCase{store: store, partitionMapper: mapper}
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

// RecordMatch commits one canonical two-sided execution. The caller must
// generate ExecutionID once per match and reuse it for every retry.
func (s *ExecutionUseCase) RecordMatch(ctx context.Context, request RecordMatchRequest) (*domain.RecordedMatch, error) {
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
		return nil, domain.ErrExecutionPartitionOwnershipLost
	}
	expectedPartition, err := s.partitionMapper.PartitionID(request.Symbol)
	if err != nil || expectedPartition != request.PartitionClaim.PartitionID {
		return nil, domain.ErrExecutionPartitionMismatch
	}
	event := &domain.ExecutionEvent{
		ID: request.ExecutionID, Symbol: request.Symbol,
		BuyOrderID: request.BuyOrderID, SellOrderID: request.SellOrderID,
		Quantity: request.Quantity, PricePaise: request.PricePaise, NotionalPaise: notional.Int64(),
	}
	result, err := s.store.RecordMatch(ctx, event, request.PartitionClaim, func(
		buyOrder, sellOrder *domain.Order,
		buyFills, sellFills []domain.Fill,
		databaseNow time.Time,
	) error {
		if buyOrder.Side != domain.OrderSideBuy || sellOrder.Side != domain.OrderSideSell ||
			buyOrder.Symbol != request.Symbol || sellOrder.Symbol != request.Symbol {
			return fmt.Errorf("%w: execution orders must be a BUY and SELL for the requested symbol", ErrInvalidExecution)
		}
		for _, order := range []*domain.Order{buyOrder, sellOrder} {
			if order.Status != domain.OrderStatusOpen && order.Status != domain.OrderStatusPartiallyFilled {
				return ErrOrderNotExecutable
			}
			if order.ExpireAt != nil && !databaseNow.Before(*order.ExpireAt) {
				return ErrOrderExpired
			}
			if order.Type != domain.OrderTypeMarket && order.Type != domain.OrderTypeLimit {
				return fmt.Errorf("%w: order type is invalid", ErrInvalidExecution)
			}
			if order.Type == domain.OrderTypeLimit {
				if order.LimitPricePaise == nil || *order.LimitPricePaise <= 0 {
					return fmt.Errorf("%w: LIMIT order has no valid limit price", ErrInvalidExecution)
				}
				if (order.Side == domain.OrderSideBuy && request.PricePaise > *order.LimitPricePaise) ||
					(order.Side == domain.OrderSideSell && request.PricePaise < *order.LimitPricePaise) {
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
		case errors.Is(err, domain.ErrNotFound):
			return nil, ErrOrderNotFound
		case errors.Is(err, domain.ErrCanonicalExecutionConflict):
			return nil, ErrExecutionIDConflict
		default:
			return nil, fmt.Errorf("record matched execution: %w", err)
		}
	}
	return result, nil
}

func fillStatus(filled, quantity int64) domain.OrderStatus {
	if filled == quantity {
		return domain.OrderStatusFilled
	}
	return domain.OrderStatusPartiallyFilled
}

package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/application/usecase"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

var (
	ErrInvalidOrderInput                = usecase.ErrInvalidOrderInput
	ErrInvalidOrderHistory              = usecase.ErrInvalidOrderHistory
	ErrIdempotencyConflict              = usecase.ErrIdempotencyConflict
	ErrOrderNotFound                    = usecase.ErrOrderNotFound
	ErrOrderCancellationNotAllowed      = usecase.ErrOrderCancellationNotAllowed
	ErrOrderCancellationConflict        = usecase.ErrOrderCancellationConflict
	ErrInvalidOrderModification         = usecase.ErrInvalidOrderModification
	ErrOrderModificationNotAllowed      = usecase.ErrOrderModificationNotAllowed
	ErrOrderModificationConflict        = usecase.ErrOrderModificationConflict
	ErrOrderTransitionConflict          = usecase.ErrOrderTransitionConflict
	ErrOrderTransitionRequiresExecution = usecase.ErrOrderTransitionRequiresExecution
	ErrInvalidExecution                 = usecase.ErrInvalidExecution
	ErrOrderNotExecutable               = usecase.ErrOrderNotExecutable
	ErrOrderExpired                     = usecase.ErrOrderExpired
	ErrWalletReservationRequired        = usecase.ErrWalletReservationRequired
	ErrPortfolioReservationRequired     = usecase.ErrPortfolioReservationRequired
	ErrMarketOrderActivationUnsupported = usecase.ErrMarketOrderActivationUnsupported
	ErrExecutionIDConflict              = usecase.ErrExecutionIDConflict
	ErrExecutionHistoryInconsistent     = usecase.ErrExecutionHistoryInconsistent
	ErrInvalidOrderExpiry               = usecase.ErrInvalidOrderExpiry
)

const (
	defaultOrderHistoryLimit = usecase.DefaultOrderHistoryLimit
	maxOrderHistoryLimit     = usecase.MaxOrderHistoryLimit
)

var indiaLocation = usecase.IndiaLocation()

type OrderStore interface{ out.OrderRepository }

type OrderService struct {
	usecase *usecase.OrderUseCase
}

func NewOrderService(orders OrderStore) *OrderService {
	return &OrderService{usecase: usecase.NewOrderUseCase(orders)}
}

type CreateOrderRequest struct {
	UserID          uuid.UUID
	IdempotencyKey  string
	Symbol          string
	Side            domain.OrderSide
	Type            domain.OrderType
	Quantity        int64
	LimitPricePaise *int64
	TimeInForce     domain.TimeInForce
	ExpireAt        *time.Time
}

type GetOrderHistoryRequest struct {
	Status    domain.OrderStatus
	Symbol    string
	Side      domain.OrderSide
	Type      domain.OrderType
	StartDate *time.Time
	EndDate   *time.Time
	Limit     int
	Offset    int
}

type ModifyOrderRequest struct {
	Quantity        *int64
	LimitPricePaise *int64
}

type RecordExecutionRequest struct {
	UserID      uuid.UUID
	OrderID     uuid.UUID
	ExecutionID string
	Quantity    int64
	PricePaise  int64
}

func (s *OrderService) CreateOrder(ctx context.Context, request CreateOrderRequest) (*domain.Order, error) {
	order, err := s.usecase.CreateOrder(ctx, usecase.CreateOrderRequest{
		UserID: request.UserID, IdempotencyKey: request.IdempotencyKey, Symbol: request.Symbol,
		Side: request.Side, Type: request.Type, Quantity: request.Quantity,
		LimitPricePaise: request.LimitPricePaise, TimeInForce: request.TimeInForce, ExpireAt: request.ExpireAt,
	})
	return order, err
}

func (s *OrderService) ExpireOrders(ctx context.Context, now time.Time, limit int) (int, error) {
	return s.usecase.ExpireOrders(ctx, now, limit)
}

func (s *OrderService) GetOrder(ctx context.Context, userID, orderID uuid.UUID) (*domain.Order, error) {
	order, err := s.usecase.GetOrder(ctx, userID, orderID)
	return order, err
}

func (s *OrderService) GetOrderHistory(ctx context.Context, userID uuid.UUID, filters GetOrderHistoryRequest) ([]domain.Order, error) {
	orders, err := s.usecase.GetOrderHistory(ctx, userID, usecase.GetOrderHistoryRequest{
		Status: filters.Status, Symbol: filters.Symbol, Side: filters.Side,
		Type: filters.Type, StartDate: filters.StartDate, EndDate: filters.EndDate, Limit: filters.Limit, Offset: filters.Offset,
	})
	return orders, err
}

func (s *OrderService) CancelOrder(ctx context.Context, userID, orderID uuid.UUID) (*domain.Order, error) {
	order, err := s.usecase.CancelOrder(ctx, userID, orderID)
	return order, err
}

func (s *OrderService) TransitionOrder(ctx context.Context, userID, orderID uuid.UUID, expectedVersion int64, to domain.OrderStatus) (*domain.Order, error) {
	order, err := s.usecase.TransitionOrder(ctx, userID, orderID, expectedVersion, to)
	return order, err
}

func (s *OrderService) ModifyOrder(ctx context.Context, userID, orderID uuid.UUID, expectedVersion int64, request ModifyOrderRequest) (*domain.Order, error) {
	order, err := s.usecase.ModifyOrder(ctx, userID, orderID, expectedVersion, usecase.ModifyOrderRequest{Quantity: request.Quantity, LimitPricePaise: request.LimitPricePaise})
	return order, err
}

func (s *OrderService) RecordExecution(ctx context.Context, request RecordExecutionRequest) (*domain.Order, error) {
	order, err := s.usecase.RecordExecution(ctx, usecase.RecordExecutionRequest{UserID: request.UserID, OrderID: request.OrderID, ExecutionID: request.ExecutionID, Quantity: request.Quantity, PricePaise: request.PricePaise})
	return order, err
}

func isOrderCancellable(status domain.OrderStatus) bool {
	return usecase.IsOrderCancellable(status)
}
func copyInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
func validateCreateOrderRequest(request CreateOrderRequest) error {
	return usecase.ValidateCreateOrderRequest(usecase.CreateOrderRequest{UserID: request.UserID, IdempotencyKey: request.IdempotencyKey, Symbol: request.Symbol, Side: domain.OrderSide(request.Side), Type: domain.OrderType(request.Type), Quantity: request.Quantity, LimitPricePaise: request.LimitPricePaise, TimeInForce: domain.TimeInForce(request.TimeInForce), ExpireAt: request.ExpireAt})
}
func validateOrderHistoryFilters(request GetOrderHistoryRequest) error {
	return usecase.ValidateOrderHistoryFilters(usecase.GetOrderHistoryRequest{Status: domain.OrderStatus(request.Status), Symbol: request.Symbol, Side: domain.OrderSide(request.Side), Type: domain.OrderType(request.Type), StartDate: request.StartDate, EndDate: request.EndDate, Limit: request.Limit, Offset: request.Offset})
}
func hashCreateOrderRequest(request CreateOrderRequest) (string, error) {
	return usecase.HashCreateOrderRequest(usecase.CreateOrderRequest{UserID: request.UserID, IdempotencyKey: request.IdempotencyKey, Symbol: request.Symbol, Side: domain.OrderSide(request.Side), Type: domain.OrderType(request.Type), Quantity: request.Quantity, LimitPricePaise: request.LimitPricePaise, TimeInForce: domain.TimeInForce(request.TimeInForce), ExpireAt: request.ExpireAt})
}
func resolveOrderExpiry(tif domain.TimeInForce, requested *time.Time, now time.Time) (*time.Time, error) {
	return usecase.ResolveOrderExpiry(tif, requested, now)
}

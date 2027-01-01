package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/application/usecase"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	compatpostgres "github.com/hashinnadin/TradeCore/services/trading/internal/compat/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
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

type OrderStore interface {
	CreateOrder(context.Context, *model.Order) error
	CreateOrderWithWalletOperation(context.Context, *model.Order, *model.WalletOperation) error
	CreateOrderWithPortfolioOperation(context.Context, *model.Order, *model.PortfolioOperation) error
	GetOrderByUserID(context.Context, uuid.UUID, uuid.UUID) (*model.Order, error)
	GetOrderByIdempotencyKey(context.Context, uuid.UUID, string) (*model.Order, error)
	GetOrderHistory(context.Context, uuid.UUID, repository.OrderHistoryFilter) ([]model.Order, error)
	CancelOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64) (bool, error)
	ModifyOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64, int64, *int64, *int64) (bool, error)
	TransitionOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64, model.OrderStatus, model.OrderStatus) (bool, error)
	RecordFill(context.Context, uuid.UUID, uuid.UUID, *model.Fill, repository.FillOrderUpdater) (*model.Order, bool, error)
	GetExpiredOrders(context.Context, time.Time, int) ([]model.Order, error)
	ExpireOrderIfVersion(context.Context, uuid.UUID, int64, model.OrderStatus, time.Time) (bool, error)
}

type OrderService struct {
	orders  OrderStore // retained for source-compatible legacy callers and tests
	usecase *usecase.OrderUseCase
}

func NewOrderService(orders OrderStore) *OrderService {
	return &OrderService{orders: orders, usecase: usecase.NewOrderUseCase(compatpostgres.NewOrderStoreAdapter(orders))}
}

type CreateOrderRequest struct {
	UserID          uuid.UUID
	IdempotencyKey  string
	Symbol          string
	Side            model.OrderSide
	Type            model.OrderType
	Quantity        int64
	LimitPricePaise *int64
	TimeInForce     model.TimeInForce
	ExpireAt        *time.Time
}

type GetOrderHistoryRequest struct {
	Status    model.OrderStatus
	Symbol    string
	Side      model.OrderSide
	Type      model.OrderType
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

func (s *OrderService) CreateOrder(ctx context.Context, request CreateOrderRequest) (*model.Order, error) {
	order, err := s.usecase.CreateOrder(ctx, usecase.CreateOrderRequest{
		UserID: request.UserID, IdempotencyKey: request.IdempotencyKey, Symbol: request.Symbol,
		Side: domain.OrderSide(request.Side), Type: domain.OrderType(request.Type), Quantity: request.Quantity,
		LimitPricePaise: request.LimitPricePaise, TimeInForce: domain.TimeInForce(request.TimeInForce), ExpireAt: request.ExpireAt,
	})
	return toLegacyOrder(order), err
}

func (s *OrderService) ExpireOrders(ctx context.Context, now time.Time, limit int) (int, error) {
	return s.usecase.ExpireOrders(ctx, now, limit)
}

func (s *OrderService) GetOrder(ctx context.Context, userID, orderID uuid.UUID) (*model.Order, error) {
	order, err := s.usecase.GetOrder(ctx, userID, orderID)
	return toLegacyOrder(order), err
}

func (s *OrderService) GetOrderHistory(ctx context.Context, userID uuid.UUID, filters GetOrderHistoryRequest) ([]model.Order, error) {
	orders, err := s.usecase.GetOrderHistory(ctx, userID, usecase.GetOrderHistoryRequest{
		Status: domain.OrderStatus(filters.Status), Symbol: filters.Symbol, Side: domain.OrderSide(filters.Side),
		Type: domain.OrderType(filters.Type), StartDate: filters.StartDate, EndDate: filters.EndDate, Limit: filters.Limit, Offset: filters.Offset,
	})
	if err != nil {
		return nil, err
	}
	result := make([]model.Order, len(orders))
	for i := range orders {
		result[i] = compatpostgres.ToPersistenceOrder(orders[i])
	}
	return result, nil
}

func (s *OrderService) CancelOrder(ctx context.Context, userID, orderID uuid.UUID) (*model.Order, error) {
	order, err := s.usecase.CancelOrder(ctx, userID, orderID)
	return toLegacyOrder(order), err
}

func (s *OrderService) TransitionOrder(ctx context.Context, userID, orderID uuid.UUID, expectedVersion int64, to model.OrderStatus) (*model.Order, error) {
	order, err := s.usecase.TransitionOrder(ctx, userID, orderID, expectedVersion, domain.OrderStatus(to))
	return toLegacyOrder(order), err
}

func (s *OrderService) ModifyOrder(ctx context.Context, userID, orderID uuid.UUID, expectedVersion int64, request ModifyOrderRequest) (*model.Order, error) {
	order, err := s.usecase.ModifyOrder(ctx, userID, orderID, expectedVersion, usecase.ModifyOrderRequest{Quantity: request.Quantity, LimitPricePaise: request.LimitPricePaise})
	return toLegacyOrder(order), err
}

func (s *OrderService) RecordExecution(ctx context.Context, request RecordExecutionRequest) (*model.Order, error) {
	order, err := s.usecase.RecordExecution(ctx, usecase.RecordExecutionRequest{UserID: request.UserID, OrderID: request.OrderID, ExecutionID: request.ExecutionID, Quantity: request.Quantity, PricePaise: request.PricePaise})
	return toLegacyOrder(order), err
}

func toLegacyOrder(order *domain.Order) *model.Order {
	if order == nil {
		return nil
	}
	record := compatpostgres.ToPersistenceOrder(*order)
	return &record
}

func isOrderCancellable(status model.OrderStatus) bool {
	return usecase.IsOrderCancellable(domain.OrderStatus(status))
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
func resolveOrderExpiry(tif model.TimeInForce, requested *time.Time, now time.Time) (*time.Time, error) {
	return usecase.ResolveOrderExpiry(domain.TimeInForce(tif), requested, now)
}

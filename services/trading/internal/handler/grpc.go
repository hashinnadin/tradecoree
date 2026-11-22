package handler

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/google/uuid"
	tradingv1 "github.com/hashinnadin/TradeCore/services/trading/gen/trading/v1"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

type orderOperations interface {
	CreateOrder(context.Context, service.CreateOrderRequest) (*model.Order, error)
	GetOrder(context.Context, uuid.UUID, uuid.UUID) (*model.Order, error)
	GetOrderHistory(context.Context, uuid.UUID, service.GetOrderHistoryRequest) ([]model.Order, error)
	ModifyOrder(context.Context, uuid.UUID, uuid.UUID, int64, service.ModifyOrderRequest) (*model.Order, error)
	CancelOrder(context.Context, uuid.UUID, uuid.UUID) (*model.Order, error)
}

// TradingGRPCServer adapts the transport contract to the existing OrderService.
// It trusts user-id metadata only from the authenticated internal caller.
type TradingGRPCServer struct {
	tradingv1.UnimplementedTradingServiceServer
	orders orderOperations
}

func NewTradingGRPCServer(orders orderOperations) *TradingGRPCServer {
	return &TradingGRPCServer{orders: orders}
}

func (s *TradingGRPCServer) CreateOrder(
	ctx context.Context,
	req *tradingv1.CreateOrderRequest,
) (*tradingv1.OrderResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	timeInForce, ok := toModelTimeInForce(req.GetTimeInForce())
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "unsupported time in force")
	}
	var expireAt *time.Time
	if req.GetExpireAt() != "" {
		parsed, err := time.Parse(time.RFC3339Nano, req.GetExpireAt())
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "expire_at must be RFC3339")
		}
		expireAt = &parsed
	}
	order, err := s.orders.CreateOrder(ctx, service.CreateOrderRequest{
		UserID:          userID,
		IdempotencyKey:  req.GetIdempotencyKey(),
		Symbol:          req.GetSymbol(),
		Side:            toModelOrderSide(req.GetSide()),
		Type:            toModelOrderType(req.GetType()),
		Quantity:        req.GetQuantity(),
		LimitPricePaise: req.LimitPricePaise,
		TimeInForce:     timeInForce,
		ExpireAt:        expireAt,
	})
	if err != nil {
		return nil, toTradingGRPCError(err)
	}
	return orderResponse(order), nil
}

func (s *TradingGRPCServer) GetOrder(
	ctx context.Context,
	req *tradingv1.GetOrderRequest,
) (*tradingv1.OrderResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	orderID, err := parseOrderID(req.GetOrderId())
	if err != nil {
		return nil, err
	}
	order, err := s.orders.GetOrder(ctx, userID, orderID)
	if err != nil {
		return nil, toTradingGRPCError(err)
	}
	return orderResponse(order), nil
}

func (s *TradingGRPCServer) GetOrderHistory(
	ctx context.Context,
	req *tradingv1.GetOrderHistoryRequest,
) (*tradingv1.GetOrderHistoryResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	statusFilter, ok := toModelOrderStatus(req.GetStatus())
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "unsupported order status")
	}
	side, ok := toModelOrderSideFilter(req.GetSide())
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "unsupported order side")
	}
	typeFilter, ok := toModelOrderTypeFilter(req.GetType())
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "unsupported order type")
	}
	startDate, err := parseOptionalTimestamp("start_date", req.GetStartDate())
	if err != nil {
		return nil, err
	}
	endDate, err := parseOptionalTimestamp("end_date", req.GetEndDate())
	if err != nil {
		return nil, err
	}
	orders, err := s.orders.GetOrderHistory(ctx, userID, service.GetOrderHistoryRequest{
		Status: statusFilter, Symbol: req.GetSymbol(), Side: side, Type: typeFilter,
		StartDate: startDate, EndDate: endDate, Limit: int(req.GetLimit()), Offset: int(req.GetOffset()),
	})
	if err != nil {
		return nil, toTradingGRPCError(err)
	}
	response := &tradingv1.GetOrderHistoryResponse{Orders: make([]*tradingv1.OrderResponse, 0, len(orders))}
	for i := range orders {
		response.Orders = append(response.Orders, orderResponse(&orders[i]))
	}
	return response, nil
}

func (s *TradingGRPCServer) ModifyOrder(
	ctx context.Context,
	req *tradingv1.ModifyOrderRequest,
) (*tradingv1.OrderResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	orderID, err := parseOrderID(req.GetOrderId())
	if err != nil {
		return nil, err
	}
	order, err := s.orders.ModifyOrder(ctx, userID, orderID, req.GetExpectedVersion(), service.ModifyOrderRequest{
		Quantity: req.Quantity, LimitPricePaise: req.LimitPricePaise,
	})
	if err != nil {
		return nil, toTradingGRPCError(err)
	}
	return orderResponse(order), nil
}

func (s *TradingGRPCServer) CancelOrder(
	ctx context.Context,
	req *tradingv1.CancelOrderRequest,
) (*tradingv1.OrderResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	userID, err := userIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	orderID, err := parseOrderID(req.GetOrderId())
	if err != nil {
		return nil, err
	}
	order, err := s.orders.CancelOrder(ctx, userID, orderID)
	if err != nil {
		return nil, toTradingGRPCError(err)
	}
	return orderResponse(order), nil
}

func userIDFromContext(ctx context.Context) (uuid.UUID, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return uuid.Nil, status.Error(codes.Unauthenticated, "missing authentication metadata")
	}
	values := md.Get("user-id")
	if len(values) != 1 || values[0] == "" {
		return uuid.Nil, status.Error(codes.Unauthenticated, "missing user identity")
	}
	userID, err := uuid.Parse(values[0])
	if err != nil || userID == uuid.Nil {
		return uuid.Nil, status.Error(codes.Unauthenticated, "invalid user identity")
	}
	return userID, nil
}

func parseOrderID(value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, status.Error(codes.InvalidArgument, "invalid order ID")
	}
	return id, nil
}

func parseOptionalTimestamp(name, value string) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "%s must be RFC3339", name)
	}
	return &parsed, nil
}

func toTradingGRPCError(err error) error {
	if err == nil {
		return nil
	}
	if status.Code(err) == codes.PermissionDenied {
		return status.Error(codes.PermissionDenied, "trading operation is not permitted")
	}
	switch {
	case errors.Is(err, service.ErrInvalidOrderInput),
		errors.Is(err, service.ErrInvalidOrderHistory),
		errors.Is(err, service.ErrInvalidOrderModification):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, service.ErrIdempotencyConflict),
		errors.Is(err, repository.ErrDuplicateOrderIdempotencyKey):
		return status.Error(codes.AlreadyExists, "idempotency key conflicts with an existing order")
	case errors.Is(err, service.ErrOrderNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		// Preserve user isolation: a different user's order is indistinguishable
		// from an order that does not exist.
		return status.Error(codes.NotFound, "order not found")
	case errors.Is(err, service.ErrOrderCancellationNotAllowed),
		errors.Is(err, service.ErrOrderCancellationConflict),
		errors.Is(err, service.ErrOrderModificationNotAllowed),
		errors.Is(err, service.ErrOrderModificationConflict),
		errors.Is(err, service.ErrOrderTransitionConflict),
		errors.Is(err, service.ErrOrderNotExecutable),
		errors.Is(err, service.ErrOrderExpired),
		errors.Is(err, model.ErrInvalidOrderStatusTransition),
		errors.Is(err, repository.ErrOrderVersionConflict):
		return status.Error(codes.FailedPrecondition, err.Error())
	default:
		log.Printf("Trading gRPC operation failed: %v", err)
		return status.Error(codes.Internal, "trading operation failed")
	}
}

func orderResponse(order *model.Order) *tradingv1.OrderResponse {
	response := &tradingv1.OrderResponse{
		OrderId: order.ID.String(), Symbol: order.Symbol,
		Side: toProtoOrderSide(order.Side), Type: toProtoOrderType(order.Type),
		Status: toProtoOrderStatus(order.Status), Quantity: order.Quantity,
		FilledQuantity: order.FilledQuantity, ReservedCashPaise: order.ReservedCashPaise,
		ReservedQuantity: order.ReservedQuantity, TimeInForce: string(order.TimeInForce),
		CreatedAt: formatTimestamp(order.CreatedAt), UpdatedAt: formatTimestamp(order.UpdatedAt),
		Version: order.Version,
	}
	if order.LimitPricePaise != nil {
		response.LimitPricePaise = order.LimitPricePaise
	}
	if order.AverageFillPricePaise != nil {
		response.AverageFillPricePaise = order.AverageFillPricePaise
	}
	if order.RejectCode != nil {
		response.RejectCode = *order.RejectCode
	}
	if order.ExpireAt != nil {
		response.ExpireAt = formatTimestamp(*order.ExpireAt)
	}
	if order.AcceptedAt != nil {
		response.AcceptedAt = formatTimestamp(*order.AcceptedAt)
	}
	if order.ClosedAt != nil {
		response.ClosedAt = formatTimestamp(*order.ClosedAt)
	}
	return response
}

func formatTimestamp(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func toModelOrderSide(value tradingv1.OrderSide) model.OrderSide {
	switch value {
	case tradingv1.OrderSide_ORDER_SIDE_BUY:
		return model.OrderSideBuy
	case tradingv1.OrderSide_ORDER_SIDE_SELL:
		return model.OrderSideSell
	default:
		return ""
	}
}

func toModelOrderSideFilter(value tradingv1.OrderSide) (model.OrderSide, bool) {
	if value == tradingv1.OrderSide_ORDER_SIDE_UNSPECIFIED {
		return "", true
	}
	side := toModelOrderSide(value)
	return side, side != ""
}

func toModelOrderType(value tradingv1.OrderType) model.OrderType {
	switch value {
	case tradingv1.OrderType_ORDER_TYPE_MARKET:
		return model.OrderTypeMarket
	case tradingv1.OrderType_ORDER_TYPE_LIMIT:
		return model.OrderTypeLimit
	default:
		return ""
	}
}

func toModelOrderTypeFilter(value tradingv1.OrderType) (model.OrderType, bool) {
	if value == tradingv1.OrderType_ORDER_TYPE_UNSPECIFIED {
		return "", true
	}
	typeValue := toModelOrderType(value)
	return typeValue, typeValue != ""
}

func toModelOrderStatus(value tradingv1.OrderStatus) (model.OrderStatus, bool) {
	switch value {
	case tradingv1.OrderStatus_ORDER_STATUS_UNSPECIFIED:
		return "", true
	case tradingv1.OrderStatus_ORDER_STATUS_PENDING:
		return model.OrderStatusPending, true
	case tradingv1.OrderStatus_ORDER_STATUS_RESERVED:
		return model.OrderStatusReserved, true
	case tradingv1.OrderStatus_ORDER_STATUS_OPEN:
		return model.OrderStatusOpen, true
	case tradingv1.OrderStatus_ORDER_STATUS_PARTIALLY_FILLED:
		return model.OrderStatusPartiallyFilled, true
	case tradingv1.OrderStatus_ORDER_STATUS_FILLED:
		return model.OrderStatusFilled, true
	case tradingv1.OrderStatus_ORDER_STATUS_CANCELLED:
		return model.OrderStatusCancelled, true
	case tradingv1.OrderStatus_ORDER_STATUS_REJECTED:
		return model.OrderStatusRejected, true
	case tradingv1.OrderStatus_ORDER_STATUS_EXPIRED:
		return model.OrderStatusExpired, true
	default:
		return "", false
	}
}

func toModelTimeInForce(value tradingv1.TimeInForce) (model.TimeInForce, bool) {
	switch value {
	case tradingv1.TimeInForce_TIME_IN_FORCE_UNSPECIFIED:
		return "", true
	case tradingv1.TimeInForce_TIME_IN_FORCE_DAY:
		return model.TimeInForceDay, true
	case tradingv1.TimeInForce_TIME_IN_FORCE_GTC:
		return model.TimeInForceGTC, true
	case tradingv1.TimeInForce_TIME_IN_FORCE_GTD:
		return model.TimeInForceGTD, true
	default:
		return "", false
	}
}

func toProtoOrderSide(side model.OrderSide) tradingv1.OrderSide {
	switch side {
	case model.OrderSideBuy:
		return tradingv1.OrderSide_ORDER_SIDE_BUY
	case model.OrderSideSell:
		return tradingv1.OrderSide_ORDER_SIDE_SELL
	default:
		return tradingv1.OrderSide_ORDER_SIDE_UNSPECIFIED
	}
}

func toProtoOrderType(orderType model.OrderType) tradingv1.OrderType {
	switch orderType {
	case model.OrderTypeMarket:
		return tradingv1.OrderType_ORDER_TYPE_MARKET
	case model.OrderTypeLimit:
		return tradingv1.OrderType_ORDER_TYPE_LIMIT
	default:
		return tradingv1.OrderType_ORDER_TYPE_UNSPECIFIED
	}
}

func toProtoOrderStatus(orderStatus model.OrderStatus) tradingv1.OrderStatus {
	switch orderStatus {
	case model.OrderStatusPending:
		return tradingv1.OrderStatus_ORDER_STATUS_PENDING
	case model.OrderStatusReserved:
		return tradingv1.OrderStatus_ORDER_STATUS_RESERVED
	case model.OrderStatusOpen:
		return tradingv1.OrderStatus_ORDER_STATUS_OPEN
	case model.OrderStatusPartiallyFilled:
		return tradingv1.OrderStatus_ORDER_STATUS_PARTIALLY_FILLED
	case model.OrderStatusFilled:
		return tradingv1.OrderStatus_ORDER_STATUS_FILLED
	case model.OrderStatusCancelled:
		return tradingv1.OrderStatus_ORDER_STATUS_CANCELLED
	case model.OrderStatusRejected:
		return tradingv1.OrderStatus_ORDER_STATUS_REJECTED
	case model.OrderStatusExpired:
		return tradingv1.OrderStatus_ORDER_STATUS_EXPIRED
	default:
		return tradingv1.OrderStatus_ORDER_STATUS_UNSPECIFIED
	}
}

var _ tradingv1.TradingServiceServer = (*TradingGRPCServer)(nil)

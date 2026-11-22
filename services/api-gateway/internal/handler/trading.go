package handler

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/api-gateway/internal/response"
	tradingv1 "github.com/hashinnadin/TradeCore/services/trading/gen/trading/v1"
	"google.golang.org/grpc/metadata"
)

type TradingHandler struct {
	client     tradingv1.TradingServiceClient
	rpcTimeout time.Duration
}

func NewTradingHandler(tradingClient tradingv1.TradingServiceClient, rpcTimeout time.Duration) *TradingHandler {
	if rpcTimeout <= 0 {
		rpcTimeout = 5 * time.Second
	}
	return &TradingHandler{client: tradingClient, rpcTimeout: rpcTimeout}
}

type createOrderRequest struct {
	IdempotencyKey  string `json:"idempotency_key" binding:"required,max=100"`
	Symbol          string `json:"symbol" binding:"required,max=20"`
	Side            string `json:"side" binding:"required,oneof=BUY SELL"`
	Type            string `json:"type" binding:"required,oneof=MARKET LIMIT"`
	Quantity        int64  `json:"quantity" binding:"required,gt=0"`
	LimitPricePaise *int64 `json:"limit_price_paise"`
	TimeInForce     string `json:"time_in_force"`
	ExpireAt        string `json:"expire_at"`
}

type modifyOrderRequest struct {
	ExpectedVersion int64  `json:"expected_version" binding:"required,gt=0"`
	Quantity        *int64 `json:"quantity"`
	LimitPricePaise *int64 `json:"limit_price_paise"`
}

// POST /api/orders
func (h *TradingHandler) CreateOrder(c *gin.Context) {
	userID, ok := authenticatedTradingUserID(c)
	if !ok {
		return
	}
	var request createOrderRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.WriteError(c, http.StatusBadRequest, "invalid order request")
		return
	}
	timeInForce, ok := tradingTimeInForce(request.TimeInForce)
	if !ok {
		response.WriteError(c, http.StatusBadRequest, "time_in_force must be DAY, GTC, or GTD")
		return
	}
	if request.ExpireAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, request.ExpireAt); err != nil {
			response.WriteError(c, http.StatusBadRequest, "expire_at must be RFC3339")
			return
		}
	}
	ctx, cancel := h.tradingContext(c, userID)
	defer cancel()
	result, err := h.client.CreateOrder(ctx, &tradingv1.CreateOrderRequest{
		IdempotencyKey:  request.IdempotencyKey,
		Symbol:          request.Symbol,
		Side:            tradingOrderSide(request.Side),
		Type:            tradingOrderType(request.Type),
		Quantity:        request.Quantity,
		LimitPricePaise: request.LimitPricePaise,
		TimeInForce:     timeInForce,
		ExpireAt:        request.ExpireAt,
	})
	if err != nil {
		response.HandleGRPCError(c, "CreateOrder", err)
		return
	}
	c.JSON(http.StatusCreated, result)
}

// GET /api/orders/:id
func (h *TradingHandler) GetOrder(c *gin.Context) {
	userID, ok := authenticatedTradingUserID(c)
	if !ok {
		return
	}
	orderID, ok := parseOrderPathID(c)
	if !ok {
		return
	}
	ctx, cancel := h.tradingContext(c, userID)
	defer cancel()
	result, err := h.client.GetOrder(ctx, &tradingv1.GetOrderRequest{OrderId: orderID})
	if err != nil {
		response.HandleGRPCError(c, "GetOrder", err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// GET /api/orders
func (h *TradingHandler) GetOrderHistory(c *gin.Context) {
	userID, ok := authenticatedTradingUserID(c)
	if !ok {
		return
	}
	statusFilter, ok := tradingOrderStatus(c.Query("status"))
	if !ok {
		response.WriteError(c, http.StatusBadRequest, "unsupported order status")
		return
	}
	side, ok := tradingOrderSideFilter(c.Query("side"))
	if !ok {
		response.WriteError(c, http.StatusBadRequest, "side must be BUY or SELL")
		return
	}
	typeFilter, ok := tradingOrderTypeFilter(c.Query("type"))
	if !ok {
		response.WriteError(c, http.StatusBadRequest, "type must be MARKET or LIMIT")
		return
	}
	startDate, ok := validDateQuery(c, "start_date")
	if !ok {
		return
	}
	endDate, ok := validDateQuery(c, "end_date")
	if !ok {
		return
	}
	limit, ok := historyIntegerQuery(c, "limit", 20, 1, 100)
	if !ok {
		return
	}
	offset, ok := historyIntegerQuery(c, "offset", 0, 0, int64(^uint32(0)>>1))
	if !ok {
		return
	}
	ctx, cancel := h.tradingContext(c, userID)
	defer cancel()
	result, err := h.client.GetOrderHistory(ctx, &tradingv1.GetOrderHistoryRequest{
		Status:    statusFilter,
		Symbol:    c.Query("symbol"),
		Side:      side,
		Type:      typeFilter,
		StartDate: startDate,
		EndDate:   endDate,
		Limit:     int32(limit),
		Offset:    int32(offset),
	})
	if err != nil {
		response.HandleGRPCError(c, "GetOrderHistory", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"orders": result.GetOrders(), "limit": limit, "offset": offset})
}

// PATCH /api/orders/:id
func (h *TradingHandler) ModifyOrder(c *gin.Context) {
	userID, ok := authenticatedTradingUserID(c)
	if !ok {
		return
	}
	orderID, ok := parseOrderPathID(c)
	if !ok {
		return
	}
	var request modifyOrderRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		response.WriteError(c, http.StatusBadRequest, "expected_version must be positive and modification fields must be valid")
		return
	}
	if request.Quantity != nil && *request.Quantity <= 0 ||
		request.LimitPricePaise != nil && *request.LimitPricePaise <= 0 ||
		request.Quantity == nil && request.LimitPricePaise == nil {
		response.WriteError(c, http.StatusBadRequest, "provide a positive quantity or limit_price_paise")
		return
	}
	ctx, cancel := h.tradingContext(c, userID)
	defer cancel()
	result, err := h.client.ModifyOrder(ctx, &tradingv1.ModifyOrderRequest{
		OrderId:         orderID,
		ExpectedVersion: request.ExpectedVersion,
		Quantity:        request.Quantity,
		LimitPricePaise: request.LimitPricePaise,
	})
	if err != nil {
		response.HandleGRPCError(c, "ModifyOrder", err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// DELETE /api/orders/:id
func (h *TradingHandler) CancelOrder(c *gin.Context) {
	userID, ok := authenticatedTradingUserID(c)
	if !ok {
		return
	}
	orderID, ok := parseOrderPathID(c)
	if !ok {
		return
	}
	ctx, cancel := h.tradingContext(c, userID)
	defer cancel()
	result, err := h.client.CancelOrder(ctx, &tradingv1.CancelOrderRequest{OrderId: orderID})
	if err != nil {
		response.HandleGRPCError(c, "CancelOrder", err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func authenticatedTradingUserID(c *gin.Context) (string, bool) {
	userID, ok := getAuthenticatedUserID(c)
	if !ok {
		return "", false
	}
	parsed, err := uuid.Parse(userID)
	if err != nil || parsed == uuid.Nil {
		response.WriteError(c, http.StatusUnauthorized, "invalid authenticated user")
		return "", false
	}
	return parsed.String(), true
}

func (h *TradingHandler) tradingContext(c *gin.Context, userID string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), h.rpcTimeout)
	return metadata.AppendToOutgoingContext(ctx, "user-id", userID), cancel
}

func parseOrderPathID(c *gin.Context) (string, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil || id == uuid.Nil {
		response.WriteError(c, http.StatusBadRequest, "invalid order ID")
		return "", false
	}
	return id.String(), true
}

func historyIntegerQuery(c *gin.Context, name string, fallback, minimum, maximum int64) (int64, bool) {
	raw := c.Query(name)
	if raw == "" {
		return fallback, true
	}
	value, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || value < minimum || value > maximum {
		response.WriteError(c, http.StatusBadRequest, name+" is outside the supported range")
		return 0, false
	}
	return value, true
}

func validDateQuery(c *gin.Context, name string) (string, bool) {
	value := c.Query(name)
	if value == "" {
		return "", true
	}
	if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
		response.WriteError(c, http.StatusBadRequest, name+" must be RFC3339")
		return "", false
	}
	return value, true
}

func tradingOrderSide(value string) tradingv1.OrderSide {
	switch value {
	case "BUY":
		return tradingv1.OrderSide_ORDER_SIDE_BUY
	case "SELL":
		return tradingv1.OrderSide_ORDER_SIDE_SELL
	default:
		return tradingv1.OrderSide_ORDER_SIDE_UNSPECIFIED
	}
}

func tradingOrderSideFilter(value string) (tradingv1.OrderSide, bool) {
	if value == "" {
		return tradingv1.OrderSide_ORDER_SIDE_UNSPECIFIED, true
	}
	side := tradingOrderSide(value)
	return side, side != tradingv1.OrderSide_ORDER_SIDE_UNSPECIFIED
}

func tradingOrderType(value string) tradingv1.OrderType {
	switch value {
	case "MARKET":
		return tradingv1.OrderType_ORDER_TYPE_MARKET
	case "LIMIT":
		return tradingv1.OrderType_ORDER_TYPE_LIMIT
	default:
		return tradingv1.OrderType_ORDER_TYPE_UNSPECIFIED
	}
}

func tradingOrderTypeFilter(value string) (tradingv1.OrderType, bool) {
	if value == "" {
		return tradingv1.OrderType_ORDER_TYPE_UNSPECIFIED, true
	}
	orderType := tradingOrderType(value)
	return orderType, orderType != tradingv1.OrderType_ORDER_TYPE_UNSPECIFIED
}

func tradingOrderStatus(value string) (tradingv1.OrderStatus, bool) {
	switch value {
	case "":
		return tradingv1.OrderStatus_ORDER_STATUS_UNSPECIFIED, true
	case "PENDING":
		return tradingv1.OrderStatus_ORDER_STATUS_PENDING, true
	case "RESERVED":
		return tradingv1.OrderStatus_ORDER_STATUS_RESERVED, true
	case "OPEN":
		return tradingv1.OrderStatus_ORDER_STATUS_OPEN, true
	case "PARTIALLY_FILLED":
		return tradingv1.OrderStatus_ORDER_STATUS_PARTIALLY_FILLED, true
	case "FILLED":
		return tradingv1.OrderStatus_ORDER_STATUS_FILLED, true
	case "CANCELLED":
		return tradingv1.OrderStatus_ORDER_STATUS_CANCELLED, true
	case "REJECTED":
		return tradingv1.OrderStatus_ORDER_STATUS_REJECTED, true
	case "EXPIRED":
		return tradingv1.OrderStatus_ORDER_STATUS_EXPIRED, true
	default:
		return tradingv1.OrderStatus_ORDER_STATUS_UNSPECIFIED, false
	}
}

func tradingTimeInForce(value string) (tradingv1.TimeInForce, bool) {
	switch value {
	case "":
		return tradingv1.TimeInForce_TIME_IN_FORCE_UNSPECIFIED, true
	case "DAY":
		return tradingv1.TimeInForce_TIME_IN_FORCE_DAY, true
	case "GTC":
		return tradingv1.TimeInForce_TIME_IN_FORCE_GTC, true
	case "GTD":
		return tradingv1.TimeInForce_TIME_IN_FORCE_GTD, true
	default:
		return tradingv1.TimeInForce_TIME_IN_FORCE_UNSPECIFIED, false
	}
}

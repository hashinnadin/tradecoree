package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	tradingv1 "github.com/hashinnadin/TradeCore/services/trading/gen/trading/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type tradingClientStub struct {
	tradingv1.TradingServiceClient
	createRequest  *tradingv1.CreateOrderRequest
	getRequest     *tradingv1.GetOrderRequest
	historyRequest *tradingv1.GetOrderHistoryRequest
	modifyRequest  *tradingv1.ModifyOrderRequest
	cancelRequest  *tradingv1.CancelOrderRequest
	method         string
	userID         string
	hasDeadline    bool
	err            error
	response       *tradingv1.OrderResponse
	history        *tradingv1.GetOrderHistoryResponse
}

func (s *tradingClientStub) capture(ctx context.Context, method string) {
	s.method = method
	_, s.hasDeadline = ctx.Deadline()
	md, _ := metadata.FromOutgoingContext(ctx)
	values := md.Get("user-id")
	if len(values) == 1 {
		s.userID = values[0]
	}
}

func (s *tradingClientStub) CreateOrder(ctx context.Context, request *tradingv1.CreateOrderRequest, _ ...grpc.CallOption) (*tradingv1.OrderResponse, error) {
	s.capture(ctx, "create")
	s.createRequest = request
	return s.response, s.err
}

func (s *tradingClientStub) GetOrder(ctx context.Context, request *tradingv1.GetOrderRequest, _ ...grpc.CallOption) (*tradingv1.OrderResponse, error) {
	s.capture(ctx, "get")
	s.getRequest = request
	return s.response, s.err
}

func (s *tradingClientStub) GetOrderHistory(ctx context.Context, request *tradingv1.GetOrderHistoryRequest, _ ...grpc.CallOption) (*tradingv1.GetOrderHistoryResponse, error) {
	s.capture(ctx, "history")
	s.historyRequest = request
	return s.history, s.err
}

func (s *tradingClientStub) ModifyOrder(ctx context.Context, request *tradingv1.ModifyOrderRequest, _ ...grpc.CallOption) (*tradingv1.OrderResponse, error) {
	s.capture(ctx, "modify")
	s.modifyRequest = request
	return s.response, s.err
}

func (s *tradingClientStub) CancelOrder(ctx context.Context, request *tradingv1.CancelOrderRequest, _ ...grpc.CallOption) (*tradingv1.OrderResponse, error) {
	s.capture(ctx, "cancel")
	s.cancelRequest = request
	return s.response, s.err
}

func TestTradingRESTEndpointsMapRequestsAndVerifiedIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	userID, orderID := uuid.New(), uuid.New()
	responseOrder := &tradingv1.OrderResponse{OrderId: orderID.String(), Status: tradingv1.OrderStatus_ORDER_STATUS_PENDING}
	client := &tradingClientStub{
		response: responseOrder,
		history:  &tradingv1.GetOrderHistoryResponse{Orders: []*tradingv1.OrderResponse{responseOrder}},
	}
	handler := NewTradingHandler(client, time.Second)
	tests := []struct {
		name, method, path, body string
		call                     gin.HandlerFunc
	}{
		{"create", http.MethodPost, "/orders", `{"user_id":"` + uuid.NewString() + `","idempotency_key":"k1","symbol":"INFY","side":"BUY","type":"LIMIT","quantity":3,"limit_price_paise":1250}`, handler.CreateOrder},
		{"get", http.MethodGet, "/orders/" + orderID.String(), "", handler.GetOrder},
		{"history", http.MethodGet, "/orders?status=EXPIRED&side=SELL&type=MARKET&limit=5&offset=2", "", handler.GetOrderHistory},
		{"modify", http.MethodPatch, "/orders/" + orderID.String(), `{"expected_version":4,"quantity":8}`, handler.ModifyOrder},
		{"cancel", http.MethodDelete, "/orders/" + orderID.String(), "", handler.CancelOrder},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client.method, client.userID = "", ""
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			if test.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			w := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(w)
			ctx.Request = request
			ctx.Params = gin.Params{{Key: "id", Value: orderID.String()}}
			ctx.Set("user_id", userID.String()) // set only by the verified JWT middleware
			test.call(ctx)
			wantStatus := http.StatusOK
			if test.name == "create" {
				wantStatus = http.StatusCreated
			}
			if w.Code != wantStatus {
				t.Fatalf("HTTP status=%d want=%d body=%s", w.Code, wantStatus, w.Body.String())
			}
			if client.method == "" || client.userID != userID.String() || !client.hasDeadline {
				t.Fatalf("RPC method=%q propagated user-id=%q deadline=%t, want user=%s with deadline", client.method, client.userID, client.hasDeadline, userID)
			}
		})
	}
	if got := client.createRequest; got == nil || got.GetSymbol() != "INFY" || got.GetQuantity() != 3 || got.GetLimitPricePaise() != 1250 {
		t.Fatalf("create gRPC request = %+v", got)
	}
	if client.getRequest == nil || client.getRequest.GetOrderId() != orderID.String() {
		t.Fatalf("get gRPC request = %+v", client.getRequest)
	}
	if client.historyRequest == nil || client.historyRequest.GetStatus() != tradingv1.OrderStatus_ORDER_STATUS_EXPIRED || client.historyRequest.GetLimit() != 5 || client.historyRequest.GetOffset() != 2 {
		t.Fatalf("history gRPC request = %+v", client.historyRequest)
	}
	if client.modifyRequest == nil || client.modifyRequest.GetExpectedVersion() != 4 || client.modifyRequest.GetQuantity() != 8 {
		t.Fatalf("modify gRPC request = %+v", client.modifyRequest)
	}
	if client.cancelRequest == nil || client.cancelRequest.GetOrderId() != orderID.String() {
		t.Fatalf("cancel gRPC request = %+v", client.cancelRequest)
	}
}

func TestTradingHandlersRejectMissingOrInvalidIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		name  string
		value any
	}{
		{name: "missing", value: nil},
		{name: "wrong type", value: 123},
		{name: "invalid UUID", value: "not-a-uuid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &tradingClientStub{}
			handler := NewTradingHandler(client, time.Second)
			request := httptest.NewRequest(http.MethodGet, "/orders/"+uuid.NewString(), nil)
			w := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(w)
			ctx.Request = request
			ctx.Params = gin.Params{{Key: "id", Value: uuid.NewString()}}
			if test.value != nil {
				ctx.Set("user_id", test.value)
			}
			handler.GetOrder(ctx)
			if w.Code != http.StatusUnauthorized || client.method != "" {
				t.Fatalf("status=%d method=%q; want 401 without RPC", w.Code, client.method)
			}
		})
	}
}

func TestTradingHandlersValidateBodyPathAndHistoryParameters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	userID := uuid.New()
	client := &tradingClientStub{}
	handler := NewTradingHandler(client, time.Second)
	tests := []struct {
		name, method, path, body string
		call                     gin.HandlerFunc
		pathID                   string
	}{
		{"invalid JSON", http.MethodPost, "/orders", `{`, handler.CreateOrder, ""},
		{"invalid side", http.MethodPost, "/orders", `{"idempotency_key":"k","symbol":"INFY","side":"HOLD","type":"MARKET","quantity":1}`, handler.CreateOrder, ""},
		{"invalid order ID", http.MethodGet, "/orders/nope", "", handler.GetOrder, "nope"},
		{"invalid history limit", http.MethodGet, "/orders?limit=101", "", handler.GetOrderHistory, ""},
		{"invalid history date", http.MethodGet, "/orders?start_date=yesterday", "", handler.GetOrderHistory, ""},
		{"empty modify", http.MethodPatch, "/orders/" + uuid.NewString(), `{"expected_version":1}`, handler.ModifyOrder, uuid.NewString()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client.method = ""
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			if test.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			w := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(w)
			ctx.Request = request
			if test.pathID != "" {
				ctx.Params = gin.Params{{Key: "id", Value: test.pathID}}
			}
			ctx.Set("user_id", userID.String())
			test.call(ctx)
			if w.Code != http.StatusBadRequest || client.method != "" {
				t.Fatalf("status=%d method=%q body=%s; want 400 without RPC", w.Code, client.method, w.Body.String())
			}
		})
	}
}

func TestTradingHandlerMapsGRPCFailuresToHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"invalid argument", status.Error(codes.InvalidArgument, "invalid order"), http.StatusBadRequest},
		{"unauthenticated", status.Error(codes.Unauthenticated, "missing identity"), http.StatusUnauthorized},
		{"permission denied", status.Error(codes.PermissionDenied, "denied"), http.StatusForbidden},
		{"not found", status.Error(codes.NotFound, "order not found"), http.StatusNotFound},
		{"already exists", status.Error(codes.AlreadyExists, "duplicate"), http.StatusConflict},
		{"failed precondition", status.Error(codes.FailedPrecondition, "order cannot be modified"), http.StatusPreconditionFailed},
		{"internal", status.Error(codes.Internal, "database secret"), http.StatusBadGateway},
		{"connection failure", errors.New("connection refused"), http.StatusBadGateway},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := &tradingClientStub{err: test.err}
			handler := NewTradingHandler(client, time.Second)
			request := httptest.NewRequest(http.MethodGet, "/orders/"+uuid.NewString(), nil)
			w := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(w)
			ctx.Request = request
			ctx.Params = gin.Params{{Key: "id", Value: uuid.NewString()}}
			ctx.Set("user_id", uuid.NewString())
			handler.GetOrder(ctx)
			if w.Code != test.want {
				t.Fatalf("HTTP status=%d want=%d body=%s", w.Code, test.want, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "database secret") {
				t.Fatal("internal gRPC error was exposed in the HTTP response")
			}
		})
	}
}

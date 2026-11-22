package handler

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	tradingv1 "github.com/hashinnadin/TradeCore/services/trading/gen/trading/v1"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type fakeOrderOperations struct {
	order       *model.Order
	orders      []model.Order
	err         error
	called      string
	userID      uuid.UUID
	orderID     uuid.UUID
	createReq   service.CreateOrderRequest
	historyReq  service.GetOrderHistoryRequest
	modifyReq   service.ModifyOrderRequest
	expectedVer int64
}

func (f *fakeOrderOperations) CreateOrder(_ context.Context, request service.CreateOrderRequest) (*model.Order, error) {
	f.called, f.userID, f.createReq = "create", request.UserID, request
	return f.order, f.err
}

func (f *fakeOrderOperations) GetOrder(_ context.Context, userID, orderID uuid.UUID) (*model.Order, error) {
	f.called, f.userID, f.orderID = "get", userID, orderID
	return f.order, f.err
}

func (f *fakeOrderOperations) GetOrderHistory(_ context.Context, userID uuid.UUID, request service.GetOrderHistoryRequest) ([]model.Order, error) {
	f.called, f.userID, f.historyReq = "history", userID, request
	return f.orders, f.err
}

func (f *fakeOrderOperations) ModifyOrder(_ context.Context, userID, orderID uuid.UUID, version int64, request service.ModifyOrderRequest) (*model.Order, error) {
	f.called, f.userID, f.orderID, f.expectedVer, f.modifyReq = "modify", userID, orderID, version, request
	return f.order, f.err
}

func (f *fakeOrderOperations) CancelOrder(_ context.Context, userID, orderID uuid.UUID) (*model.Order, error) {
	f.called, f.userID, f.orderID = "cancel", userID, orderID
	return f.order, f.err
}

func TestTradingGRPCServerCreateOrderMapsRequestAndIdentity(t *testing.T) {
	userID := uuid.New()
	limitPrice := int64(12345)
	expiry := time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano)
	order := testOrder(userID)
	fake := &fakeOrderOperations{order: order}
	server := NewTradingGRPCServer(fake)
	response, err := server.CreateOrder(tradingUserContext(userID), &tradingv1.CreateOrderRequest{
		IdempotencyKey: "request-1", Symbol: "INFY", Side: tradingv1.OrderSide_ORDER_SIDE_BUY,
		Type: tradingv1.OrderType_ORDER_TYPE_LIMIT, Quantity: 5, LimitPricePaise: &limitPrice,
		TimeInForce: tradingv1.TimeInForce_TIME_IN_FORCE_GTD, ExpireAt: expiry,
	})
	if err != nil {
		t.Fatalf("CreateOrder() error = %v", err)
	}
	if fake.called != "create" || fake.createReq.UserID != userID || fake.createReq.Side != model.OrderSideBuy ||
		fake.createReq.Type != model.OrderTypeLimit || fake.createReq.TimeInForce != model.TimeInForceGTD ||
		fake.createReq.LimitPricePaise == nil || *fake.createReq.LimitPricePaise != limitPrice || fake.createReq.ExpireAt == nil {
		t.Fatalf("CreateOrder() service request was not mapped correctly: %+v", fake.createReq)
	}
	if response.GetOrderId() != order.ID.String() || response.GetStatus() != tradingv1.OrderStatus_ORDER_STATUS_PENDING {
		t.Fatalf("CreateOrder() response = %+v", response)
	}
}

func TestTradingGRPCTransportRoundTrip(t *testing.T) {
	userID := uuid.New()
	fake := &fakeOrderOperations{order: testOrder(userID)}
	listener := bufconn.Listen(1024 * 1024)
	grpcServer := grpc.NewServer()
	tradingv1.RegisterTradingServiceServer(grpcServer, NewTradingGRPCServer(fake))
	go func() { _ = grpcServer.Serve(listener) }()
	t.Cleanup(grpcServer.Stop)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	connection, err := grpc.NewClient("passthrough:///trading-test",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("create in-process Trading gRPC connection: %v", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", userID.String())
	response, err := tradingv1.NewTradingServiceClient(connection).GetOrder(ctx, &tradingv1.GetOrderRequest{OrderId: fake.order.ID.String()})
	if err != nil {
		t.Fatalf("in-process GetOrder RPC: %v", err)
	}
	if response.GetOrderId() != fake.order.ID.String() || fake.called != "get" || fake.userID != userID {
		t.Fatalf("RPC response=%+v service call=%q user=%s", response, fake.called, fake.userID)
	}
}

func TestTradingGRPCServerCreateOrderRejectsInvalidTimestampAndEnum(t *testing.T) {
	userID := uuid.New()
	tests := []struct {
		name string
		req  *tradingv1.CreateOrderRequest
	}{
		{name: "invalid expiry", req: &tradingv1.CreateOrderRequest{ExpireAt: "tomorrow"}},
		{name: "unknown time in force", req: &tradingv1.CreateOrderRequest{TimeInForce: tradingv1.TimeInForce(99)}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeOrderOperations{}
			_, err := NewTradingGRPCServer(fake).CreateOrder(tradingUserContext(userID), test.req)
			if status.Code(err) != codes.InvalidArgument || fake.called != "" {
				t.Fatalf("CreateOrder() error=%v call=%q; want InvalidArgument before service", err, fake.called)
			}
		})
	}
}

func TestTradingGRPCServerRequiresUserIdentity(t *testing.T) {
	server := NewTradingGRPCServer(&fakeOrderOperations{})
	_, err := server.GetOrder(context.Background(), &tradingv1.GetOrderRequest{OrderId: uuid.NewString()})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("GetOrder() error code = %s, want Unauthenticated", status.Code(err))
	}
}

func TestTradingGRPCServerGetAndCancelValidateOrderID(t *testing.T) {
	server := NewTradingGRPCServer(&fakeOrderOperations{})
	ctx := tradingUserContext(uuid.New())
	if _, err := server.GetOrder(ctx, &tradingv1.GetOrderRequest{OrderId: "bad"}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("GetOrder() invalid ID code = %s", status.Code(err))
	}
	if _, err := server.CancelOrder(ctx, &tradingv1.CancelOrderRequest{OrderId: uuid.Nil.String()}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("CancelOrder() nil ID code = %s", status.Code(err))
	}
}

func TestTradingGRPCServerHistoryMapsFiltersAndRejectsUnknownEnums(t *testing.T) {
	userID := uuid.New()
	start := "2026-01-01T00:00:00Z"
	end := "2026-01-31T23:59:59Z"
	fake := &fakeOrderOperations{orders: []model.Order{*testOrder(userID)}}
	server := NewTradingGRPCServer(fake)
	response, err := server.GetOrderHistory(tradingUserContext(userID), &tradingv1.GetOrderHistoryRequest{
		Status: tradingv1.OrderStatus_ORDER_STATUS_EXPIRED, Symbol: "INFY",
		Side: tradingv1.OrderSide_ORDER_SIDE_SELL, Type: tradingv1.OrderType_ORDER_TYPE_MARKET,
		StartDate: start, EndDate: end, Limit: 10, Offset: 20,
	})
	if err != nil {
		t.Fatalf("GetOrderHistory() error = %v", err)
	}
	if fake.historyReq.Status != model.OrderStatusExpired || fake.historyReq.Side != model.OrderSideSell ||
		fake.historyReq.Type != model.OrderTypeMarket || fake.historyReq.StartDate == nil || fake.historyReq.EndDate == nil ||
		fake.historyReq.Limit != 10 || fake.historyReq.Offset != 20 || len(response.GetOrders()) != 1 {
		t.Fatalf("history filters or response mapped incorrectly: request=%+v response=%+v", fake.historyReq, response)
	}
	_, err = server.GetOrderHistory(tradingUserContext(userID), &tradingv1.GetOrderHistoryRequest{Status: tradingv1.OrderStatus(99)})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("unknown status error code = %s, want InvalidArgument", status.Code(err))
	}
}

func TestTradingGRPCServerModifyPreservesOptionalFields(t *testing.T) {
	userID, orderID := uuid.New(), uuid.New()
	quantity := int64(25)
	fake := &fakeOrderOperations{order: testOrder(userID)}
	_, err := NewTradingGRPCServer(fake).ModifyOrder(tradingUserContext(userID), &tradingv1.ModifyOrderRequest{
		OrderId: orderID.String(), ExpectedVersion: 7, Quantity: &quantity,
	})
	if err != nil {
		t.Fatalf("ModifyOrder() error = %v", err)
	}
	if fake.called != "modify" || fake.orderID != orderID || fake.expectedVer != 7 || fake.modifyReq.Quantity == nil ||
		*fake.modifyReq.Quantity != quantity || fake.modifyReq.LimitPricePaise != nil {
		t.Fatalf("ModifyOrder() request mapping = %+v", fake)
	}
}

func TestTradingGRPCErrorMapping(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want codes.Code
	}{
		{name: "invalid argument", err: service.ErrInvalidOrderInput, want: codes.InvalidArgument},
		{name: "idempotency conflict", err: service.ErrIdempotencyConflict, want: codes.AlreadyExists},
		{name: "not found", err: service.ErrOrderNotFound, want: codes.NotFound},
		{name: "permission denied", err: status.Error(codes.PermissionDenied, "denied"), want: codes.PermissionDenied},
		{name: "failed precondition", err: service.ErrOrderCancellationNotAllowed, want: codes.FailedPrecondition},
		{name: "unknown internal", err: errors.New("database unavailable"), want: codes.Internal},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := status.Code(toTradingGRPCError(test.err)); got != test.want {
				t.Fatalf("toTradingGRPCError() code = %s, want %s", got, test.want)
			}
		})
	}
	if got := status.Code(toTradingGRPCError(repository.ErrOrderVersionConflict)); got != codes.FailedPrecondition {
		t.Fatalf("version conflict code = %s, want FailedPrecondition", got)
	}
}

func tradingUserContext(userID uuid.UUID) context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("user-id", userID.String()))
}

func testOrder(userID uuid.UUID) *model.Order {
	now := time.Now().UTC()
	return &model.Order{
		ID: uuid.New(), UserID: userID, Symbol: "INFY", Side: model.OrderSideBuy,
		Type: model.OrderTypeLimit, Status: model.OrderStatusPending, Quantity: 10,
		TimeInForce: model.TimeInForceGTC, CreatedAt: now, UpdatedAt: now, Version: 1,
	}
}

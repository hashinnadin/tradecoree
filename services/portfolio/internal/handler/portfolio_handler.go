package handler

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/portfolio/application/usecase"
	portfoliov1 "github.com/hashinnadin/TradeCore/services/portfolio/gen/portfolio/v1"
	"github.com/hashinnadin/TradeCore/services/portfolio/internal/model"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type PortfolioGRPCServer struct {
	portfoliov1.UnimplementedPortfolioServiceServer
	service *usecase.PortfolioUseCase
}

func NewPortfolioGRPCServer(portfolioService *usecase.PortfolioUseCase) *PortfolioGRPCServer {
	return &PortfolioGRPCServer{service: portfolioService}
}

func (h *PortfolioGRPCServer) ReserveShares(ctx context.Context, request *portfoliov1.ReserveSharesRequest) (*portfoliov1.ShareReservationResponse, error) {
	userID, err := authenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	reservation, err := h.service.ReserveShares(ctx, usecase.ReserveSharesRequest{
		UserID: userID, OrderID: request.GetOrderId(), Symbol: request.GetSymbol(),
		Quantity: request.GetQuantity(), IdempotencyKey: request.GetIdempotencyKey(),
	})
	if err != nil {
		return nil, mapServiceError(err)
	}
	return reservationResponse(reservation), nil
}

func (h *PortfolioGRPCServer) ReleaseShares(ctx context.Context, request *portfoliov1.ReleaseSharesRequest) (*portfoliov1.ShareReservationResponse, error) {
	userID, err := authenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	reservation, err := h.service.ReleaseShares(ctx, usecase.ReleaseSharesRequest{
		UserID: userID, OrderID: request.GetOrderId(), IdempotencyKey: request.GetIdempotencyKey(),
	})
	if err != nil {
		return nil, mapServiceError(err)
	}
	return reservationResponse(reservation), nil
}

func (h *PortfolioGRPCServer) GetHolding(ctx context.Context, request *portfoliov1.GetHoldingRequest) (*portfoliov1.Holding, error) {
	userID, err := authenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	holding, err := h.service.GetHolding(ctx, usecase.GetHoldingRequest{UserID: userID, Symbol: request.GetSymbol()})
	if err != nil {
		return nil, mapServiceError(err)
	}
	return holdingResponse(*holding), nil
}

func (h *PortfolioGRPCServer) GetHoldings(ctx context.Context, request *portfoliov1.GetHoldingsRequest) (*portfoliov1.GetHoldingsResponse, error) {
	userID, err := authenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	result, err := h.service.GetHoldings(ctx, usecase.GetHoldingsRequest{UserID: userID, Limit: int(request.GetLimit()), Offset: int(request.GetOffset())})
	if err != nil {
		return nil, mapServiceError(err)
	}
	response := &portfoliov1.GetHoldingsResponse{Holdings: make([]*portfoliov1.Holding, 0, len(result.Holdings)), Limit: int32(result.Limit), Offset: int32(result.Offset)}
	for _, holding := range result.Holdings {
		response.Holdings = append(response.Holdings, holdingResponse(holding))
	}
	return response, nil
}

func authenticatedUserID(ctx context.Context) (uuid.UUID, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return uuid.Nil, status.Error(codes.Unauthenticated, "authenticated user identity is required")
	}
	values := md.Get("user-id")
	if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
		return uuid.Nil, status.Error(codes.Unauthenticated, "exactly one user-id metadata value is required")
	}
	userID, err := uuid.Parse(values[0])
	if err != nil || userID == uuid.Nil {
		return uuid.Nil, status.Error(codes.Unauthenticated, "user-id metadata must be a valid UUID")
	}
	return userID, nil
}

func reservationResponse(reservation *usecase.ShareReservationResult) *portfoliov1.ShareReservationResponse {
	statusValue := portfoliov1.ShareReservationStatus_SHARE_RESERVATION_STATUS_ACTIVE
	if reservation.Status == model.ReservationStatusReleased {
		statusValue = portfoliov1.ShareReservationStatus_SHARE_RESERVATION_STATUS_RELEASED
	}
	return &portfoliov1.ShareReservationResponse{
		OrderId: reservation.OrderID.String(), Symbol: reservation.Symbol,
		InitialQuantity: reservation.InitialQuantity, ConsumedQuantity: reservation.ConsumedQuantity,
		ReleasedQuantity: reservation.ReleasedQuantity, RemainingQuantity: reservation.RemainingQuantity,
		Status: statusValue,
	}
}

func holdingResponse(holding usecase.HoldingResult) *portfoliov1.Holding {
	return &portfoliov1.Holding{
		HoldingId: holding.ID.String(), Symbol: holding.Symbol,
		TotalQuantity: holding.TotalQuantity, ReservedQuantity: holding.ReservedQuantity,
		AvailableQuantity:    holding.AvailableQuantity,
		AverageBuyPricePaise: holding.AverageBuyPricePaise, Version: holding.Version,
		CreatedAt: holding.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: holding.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func mapServiceError(err error) error {
	if errors.Is(err, model.ErrInvalidInput) {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	switch {
	case errors.Is(err, model.ErrHoldingNotFound), errors.Is(err, model.ErrReservationNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, model.ErrInsufficientShares):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, model.ErrIdempotencyConflict), errors.Is(err, model.ErrReservationExists):
		return status.Error(codes.AlreadyExists, err.Error())
	default:
		return status.Error(codes.Internal, "portfolio operation failed")
	}
}

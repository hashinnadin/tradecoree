package handler

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	portfoliov1 "github.com/hashinnadin/TradeCore/services/portfolio/gen/portfolio/v1"
	"github.com/hashinnadin/TradeCore/services/portfolio/internal/model"
	"github.com/hashinnadin/TradeCore/services/portfolio/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type PortfolioGRPCServer struct {
	portfoliov1.UnimplementedPortfolioServiceServer
	service *service.PortfolioService
}

func NewPortfolioGRPCServer(portfolioService *service.PortfolioService) *PortfolioGRPCServer {
	return &PortfolioGRPCServer{service: portfolioService}
}

func (h *PortfolioGRPCServer) ReserveShares(ctx context.Context, request *portfoliov1.ReserveSharesRequest) (*portfoliov1.ShareReservationResponse, error) {
	userID, err := authenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	reservation, err := h.service.ReserveShares(ctx, userID, request)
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
	reservation, err := h.service.ReleaseShares(ctx, userID, request)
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
	holding, err := h.service.GetHolding(ctx, userID, request.GetSymbol())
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
	holdings, limit, offset, err := h.service.GetHoldings(ctx, userID, int(request.GetLimit()), int(request.GetOffset()))
	if err != nil {
		return nil, mapServiceError(err)
	}
	response := &portfoliov1.GetHoldingsResponse{Holdings: make([]*portfoliov1.Holding, 0, len(holdings)), Limit: int32(limit), Offset: int32(offset)}
	for _, holding := range holdings {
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

func reservationResponse(reservation *model.ShareReservation) *portfoliov1.ShareReservationResponse {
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

func holdingResponse(holding model.Holding) *portfoliov1.Holding {
	return &portfoliov1.Holding{
		HoldingId: holding.ID.String(), Symbol: holding.Symbol,
		TotalQuantity: holding.TotalQuantity, ReservedQuantity: holding.ReservedQuantity,
		AvailableQuantity:    holding.TotalQuantity - holding.ReservedQuantity,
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

package usecase

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/portfolio/application/port/out"
	"github.com/hashinnadin/TradeCore/services/portfolio/internal/model"
)

const (
	defaultPageSize = 20
	maximumPageSize = 100
)

var validSymbol = regexp.MustCompile(`^[A-Z0-9][A-Z0-9._-]{0,31}$`)

type ReserveSharesRequest struct {
	UserID         uuid.UUID
	OrderID        string
	Symbol         string
	Quantity       int64
	IdempotencyKey string
}

type ReleaseSharesRequest struct {
	UserID         uuid.UUID
	OrderID        string
	IdempotencyKey string
}

type GetHoldingRequest struct {
	UserID uuid.UUID
	Symbol string
}

type GetHoldingsRequest struct {
	UserID uuid.UUID
	Limit  int
	Offset int
}

type ShareReservationResult struct {
	OrderID           uuid.UUID
	Symbol            string
	InitialQuantity   int64
	ConsumedQuantity  int64
	ReleasedQuantity  int64
	RemainingQuantity int64
	Status            model.ReservationStatus
}

type HoldingResult struct {
	ID                   uuid.UUID
	Symbol               string
	TotalQuantity        int64
	ReservedQuantity     int64
	AvailableQuantity    int64
	AverageBuyPricePaise int64
	Version              int64
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

type HoldingsResult struct {
	Holdings []HoldingResult
	Limit    int
	Offset   int
}

type PortfolioUseCase struct{ repository out.PortfolioRepository }

func NewPortfolioUseCase(repository out.PortfolioRepository) *PortfolioUseCase {
	return &PortfolioUseCase{repository: repository}
}

func (s *PortfolioUseCase) ReserveShares(ctx context.Context, request ReserveSharesRequest) (*ShareReservationResult, error) {
	if request.UserID == uuid.Nil {
		return nil, fmt.Errorf("%w: authenticated user and request are required", model.ErrInvalidInput)
	}
	orderID, err := uuid.Parse(request.OrderID)
	if err != nil || orderID == uuid.Nil {
		return nil, fmt.Errorf("%w: order_id must be a valid UUID", model.ErrInvalidInput)
	}
	symbol := strings.TrimSpace(request.Symbol)
	if !validSymbol.MatchString(symbol) {
		return nil, fmt.Errorf("%w: symbol is invalid; use uppercase ticker characters", model.ErrInvalidInput)
	}
	if request.Quantity <= 0 {
		return nil, fmt.Errorf("%w: quantity must be positive", model.ErrInvalidInput)
	}
	key := strings.TrimSpace(request.IdempotencyKey)
	if key == "" || len(key) > 200 {
		return nil, fmt.Errorf("%w: idempotency_key must contain 1 to 200 characters", model.ErrInvalidInput)
	}
	reservation, err := s.repository.ReserveShares(ctx, request.UserID, orderID, symbol, request.Quantity, key)
	if err != nil {
		return nil, err
	}
	return reservationResult(reservation), nil
}

func (s *PortfolioUseCase) ReleaseShares(ctx context.Context, request ReleaseSharesRequest) (*ShareReservationResult, error) {
	if request.UserID == uuid.Nil {
		return nil, fmt.Errorf("%w: authenticated user and request are required", model.ErrInvalidInput)
	}
	orderID, err := uuid.Parse(request.OrderID)
	if err != nil || orderID == uuid.Nil {
		return nil, fmt.Errorf("%w: order_id must be a valid UUID", model.ErrInvalidInput)
	}
	key := strings.TrimSpace(request.IdempotencyKey)
	if key == "" || len(key) > 200 {
		return nil, fmt.Errorf("%w: idempotency_key must contain 1 to 200 characters", model.ErrInvalidInput)
	}
	reservation, err := s.repository.ReleaseShares(ctx, request.UserID, orderID, key)
	if err != nil {
		return nil, err
	}
	return reservationResult(reservation), nil
}

func (s *PortfolioUseCase) GetHolding(ctx context.Context, request GetHoldingRequest) (*HoldingResult, error) {
	if request.UserID == uuid.Nil {
		return nil, fmt.Errorf("%w: authenticated user is required", model.ErrInvalidInput)
	}
	symbol := strings.TrimSpace(request.Symbol)
	if !validSymbol.MatchString(symbol) {
		return nil, fmt.Errorf("%w: symbol is invalid; use uppercase ticker characters", model.ErrInvalidInput)
	}
	holding, err := s.repository.GetHolding(ctx, request.UserID, symbol)
	if err != nil {
		return nil, err
	}
	return holdingResult(holding), nil
}

func (s *PortfolioUseCase) GetHoldings(ctx context.Context, request GetHoldingsRequest) (*HoldingsResult, error) {
	if request.UserID == uuid.Nil {
		return nil, fmt.Errorf("%w: authenticated user is required", model.ErrInvalidInput)
	}
	if request.Limit < 0 || request.Offset < 0 {
		return nil, fmt.Errorf("%w: limit and offset cannot be negative", model.ErrInvalidInput)
	}
	if request.Limit == 0 {
		request.Limit = defaultPageSize
	}
	if request.Limit > maximumPageSize {
		request.Limit = maximumPageSize
	}
	holdings, err := s.repository.GetHoldings(ctx, request.UserID, request.Limit, request.Offset)
	if err != nil {
		return nil, err
	}
	results := make([]HoldingResult, 0, len(holdings))
	for _, holding := range holdings {
		results = append(results, *holdingResult(&holding))
	}
	return &HoldingsResult{Holdings: results, Limit: request.Limit, Offset: request.Offset}, nil
}

func holdingResult(holding *model.Holding) *HoldingResult {
	return &HoldingResult{
		ID: holding.ID, Symbol: holding.Symbol, TotalQuantity: holding.TotalQuantity,
		ReservedQuantity: holding.ReservedQuantity, AvailableQuantity: holding.TotalQuantity - holding.ReservedQuantity,
		AverageBuyPricePaise: holding.AverageBuyPricePaise, Version: holding.Version,
		CreatedAt: holding.CreatedAt, UpdatedAt: holding.UpdatedAt,
	}
}

func reservationResult(reservation *model.ShareReservation) *ShareReservationResult {
	return &ShareReservationResult{
		OrderID: reservation.OrderID, Symbol: reservation.Symbol,
		InitialQuantity: reservation.InitialQuantity, ConsumedQuantity: reservation.ConsumedQuantity,
		ReleasedQuantity: reservation.ReleasedQuantity, RemainingQuantity: reservation.RemainingQuantity,
		Status: reservation.Status,
	}
}

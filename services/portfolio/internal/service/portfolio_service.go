package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/portfolio/gen/portfolio/v1"
	"github.com/hashinnadin/TradeCore/services/portfolio/internal/model"
)

const (
	defaultPageSize = 20
	maximumPageSize = 100
)

var validSymbol = regexp.MustCompile(`^[A-Z0-9][A-Z0-9._-]{0,31}$`)

type Repository interface {
	ReserveShares(context.Context, uuid.UUID, uuid.UUID, string, int64, string) (*model.ShareReservation, error)
	ReleaseShares(context.Context, uuid.UUID, uuid.UUID, string) (*model.ShareReservation, error)
	GetHolding(context.Context, uuid.UUID, string) (*model.Holding, error)
	GetHoldings(context.Context, uuid.UUID, int, int) ([]model.Holding, error)
}

type PortfolioService struct{ repository Repository }

func NewPortfolioService(repository Repository) *PortfolioService {
	return &PortfolioService{repository: repository}
}

func (s *PortfolioService) ReserveShares(ctx context.Context, userID uuid.UUID, request *portfoliov1.ReserveSharesRequest) (*model.ShareReservation, error) {
	if userID == uuid.Nil || request == nil {
		return nil, fmt.Errorf("%w: authenticated user and request are required", model.ErrInvalidInput)
	}
	orderID, err := uuid.Parse(request.GetOrderId())
	if err != nil || orderID == uuid.Nil {
		return nil, fmt.Errorf("%w: order_id must be a valid UUID", model.ErrInvalidInput)
	}
	symbol := strings.TrimSpace(request.GetSymbol())
	if !validSymbol.MatchString(symbol) {
		return nil, fmt.Errorf("%w: symbol is invalid; use uppercase ticker characters", model.ErrInvalidInput)
	}
	if request.GetQuantity() <= 0 {
		return nil, fmt.Errorf("%w: quantity must be positive", model.ErrInvalidInput)
	}
	key := strings.TrimSpace(request.GetIdempotencyKey())
	if key == "" || len(key) > 200 {
		return nil, fmt.Errorf("%w: idempotency_key must contain 1 to 200 characters", model.ErrInvalidInput)
	}
	return s.repository.ReserveShares(ctx, userID, orderID, symbol, request.GetQuantity(), key)
}

func (s *PortfolioService) ReleaseShares(ctx context.Context, userID uuid.UUID, request *portfoliov1.ReleaseSharesRequest) (*model.ShareReservation, error) {
	if userID == uuid.Nil || request == nil {
		return nil, fmt.Errorf("%w: authenticated user and request are required", model.ErrInvalidInput)
	}
	orderID, err := uuid.Parse(request.GetOrderId())
	if err != nil || orderID == uuid.Nil {
		return nil, fmt.Errorf("%w: order_id must be a valid UUID", model.ErrInvalidInput)
	}
	key := strings.TrimSpace(request.GetIdempotencyKey())
	if key == "" || len(key) > 200 {
		return nil, fmt.Errorf("%w: idempotency_key must contain 1 to 200 characters", model.ErrInvalidInput)
	}
	return s.repository.ReleaseShares(ctx, userID, orderID, key)
}

func (s *PortfolioService) GetHolding(ctx context.Context, userID uuid.UUID, symbol string) (*model.Holding, error) {
	if userID == uuid.Nil {
		return nil, fmt.Errorf("%w: authenticated user is required", model.ErrInvalidInput)
	}
	symbol = strings.TrimSpace(symbol)
	if !validSymbol.MatchString(symbol) {
		return nil, fmt.Errorf("%w: symbol is invalid; use uppercase ticker characters", model.ErrInvalidInput)
	}
	return s.repository.GetHolding(ctx, userID, symbol)
}

func (s *PortfolioService) GetHoldings(ctx context.Context, userID uuid.UUID, limit, offset int) ([]model.Holding, int, int, error) {
	if userID == uuid.Nil {
		return nil, 0, 0, fmt.Errorf("%w: authenticated user is required", model.ErrInvalidInput)
	}
	if limit < 0 || offset < 0 {
		return nil, 0, 0, fmt.Errorf("%w: limit and offset cannot be negative", model.ErrInvalidInput)
	}
	if limit == 0 {
		limit = defaultPageSize
	}
	if limit > maximumPageSize {
		limit = maximumPageSize
	}
	holdings, err := s.repository.GetHoldings(ctx, userID, limit, offset)
	return holdings, limit, offset, err
}

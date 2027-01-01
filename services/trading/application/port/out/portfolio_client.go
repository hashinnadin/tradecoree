package out

import (
	"context"

	"github.com/google/uuid"
)

type PortfolioReservationRequest struct {
	UserID         uuid.UUID
	OrderID        uuid.UUID
	Symbol         string
	Quantity       int64
	IdempotencyKey string
}

type PortfolioReleaseRequest struct {
	UserID         uuid.UUID
	OrderID        uuid.UUID
	Symbol         string
	Quantity       int64
	IdempotencyKey string
}

type PortfolioClient interface {
	ReserveShares(context.Context, PortfolioReservationRequest) error
	ReleaseShares(context.Context, PortfolioReleaseRequest) error
}

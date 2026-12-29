package out

import (
	"context"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/portfolio/internal/model"
)

// PortfolioRepository is the persistence capability required by Portfolio use cases.
type PortfolioRepository interface {
	ReserveShares(context.Context, uuid.UUID, uuid.UUID, string, int64, string) (*model.ShareReservation, error)
	ReleaseShares(context.Context, uuid.UUID, uuid.UUID, string) (*model.ShareReservation, error)
	GetHolding(context.Context, uuid.UUID, string) (*model.Holding, error)
	GetHoldings(context.Context, uuid.UUID, int, int) ([]model.Holding, error)
}

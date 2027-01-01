package out

import (
	"context"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

// PortfolioOperationStore provides durable Portfolio operation workflows to
// application workers. Implementations keep each completion workflow atomic.
type PortfolioOperationStore interface {
	ClaimNext(context.Context, time.Duration) (*domain.PortfolioOperation, error)
	Retry(context.Context, *domain.PortfolioOperation, string, time.Duration) error
	CompleteReservation(context.Context, *domain.PortfolioOperation) error
	FailReservation(context.Context, *domain.PortfolioOperation, string, string) error
	CompleteRelease(context.Context, *domain.PortfolioOperation) error
	FailPermanently(context.Context, *domain.PortfolioOperation, string) error
}

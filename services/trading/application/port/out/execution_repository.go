package out

import (
	"context"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

type MatchOrderUpdater func(*domain.Order, *domain.Order, []domain.Fill, []domain.Fill, time.Time) error

// ExecutionRepository records the canonical execution, two fill legs, order
// aggregates and downstream settlement intents as one atomic persistence unit.
type ExecutionRepository interface {
	RecordMatch(context.Context, *domain.ExecutionEvent, domain.ExecutionPartitionClaim, MatchOrderUpdater) (*domain.RecordedMatch, error)
}

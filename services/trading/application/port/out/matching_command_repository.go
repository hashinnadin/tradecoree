package out

import (
	"context"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

type MatchingCommandRepository interface {
	ClaimNext(context.Context, int, string, int64, time.Duration) (*domain.MatchingCommand, error)
	Complete(context.Context, *domain.MatchingCommand) error
	Retry(context.Context, *domain.MatchingCommand, string, time.Duration) error
	Fail(context.Context, *domain.MatchingCommand, string) error
}

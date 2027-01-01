package out

import (
	"context"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

// WalletOperationStore provides durable Wallet operation workflows to
// application workers. Implementations keep each completion workflow atomic.
type WalletOperationStore interface {
	ClaimNext(context.Context, time.Duration) (*domain.WalletOperation, error)
	Retry(context.Context, *domain.WalletOperation, string, time.Duration) error
	CompleteReservation(context.Context, *domain.WalletOperation) error
	FailReservation(context.Context, *domain.WalletOperation, string, string) error
	CompleteRelease(context.Context, *domain.WalletOperation) error
	FailPermanently(context.Context, *domain.WalletOperation, string) error
}

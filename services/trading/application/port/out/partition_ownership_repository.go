package out

import (
	"context"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

type PartitionOwnershipRepository interface {
	AcquirePartition(context.Context, int, string, time.Duration) (*domain.PartitionOwnership, error)
	RenewPartitionLease(context.Context, int, string, int64, time.Duration) error
	ReleasePartition(context.Context, int, string, int64) error
}

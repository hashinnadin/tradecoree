package out

import (
	"context"
	"time"
)

type RecoveryRepository interface {
	GetOrdersForRecovery(context.Context, time.Time, RecoveryCursor, int) (RecoveryOrderPage, error)
}

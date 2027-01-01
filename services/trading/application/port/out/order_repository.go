package out

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

const MaxRecoveryBatchSize = 500

// OrderHistoryFilter is an application-owned query description.
type OrderHistoryFilter struct {
	Status    domain.OrderStatus
	Symbol    string
	Side      domain.OrderSide
	Type      domain.OrderType
	StartDate *time.Time
	EndDate   *time.Time
	Limit     int
	Offset    int
}

type RecoveryCursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
	HasValue  bool
}

type RecoveryOrderRecord struct {
	Order        domain.Order
	FillQuantity string
	FillCount    int64
}

type RecoveryOrderPage struct {
	Cutoff time.Time
	Orders []RecoveryOrderRecord
}

type FillOrderUpdater func(*domain.Order, []domain.Fill, time.Time) error

// OrderRepository exposes the complete persistence operations used by order
// use cases. Transactional operations remain atomic at the adapter boundary.
type OrderRepository interface {
	CreateOrder(context.Context, *domain.Order) error
	CreateOrderWithWalletOperation(context.Context, *domain.Order, *domain.WalletOperation) error
	CreateOrderWithPortfolioOperation(context.Context, *domain.Order, *domain.PortfolioOperation) error
	GetOrderByUserID(context.Context, uuid.UUID, uuid.UUID) (*domain.Order, error)
	GetOrderByIdempotencyKey(context.Context, uuid.UUID, string) (*domain.Order, error)
	GetOrderHistory(context.Context, uuid.UUID, OrderHistoryFilter) ([]domain.Order, error)
	CancelOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64) (bool, error)
	ModifyOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64, int64, *int64, *int64) (bool, error)
	TransitionOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64, domain.OrderStatus, domain.OrderStatus) (bool, error)
	RecordFill(context.Context, uuid.UUID, uuid.UUID, *domain.Fill, FillOrderUpdater) (*domain.Order, bool, error)
	GetExpiredOrders(context.Context, time.Time, int) ([]domain.Order, error)
	ExpireOrderIfVersion(context.Context, uuid.UUID, int64, domain.OrderStatus, time.Time) (bool, error)
}

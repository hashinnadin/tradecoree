package postgres

import (
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"gorm.io/gorm"
)

// Persistence enum aliases keep the database record fields strongly typed
// against the domain values without making domain depend on GORM.
type OrderSide = domain.OrderSide

const (
	OrderSideBuy  = domain.OrderSideBuy
	OrderSideSell = domain.OrderSideSell
)

type OrderType = domain.OrderType

const (
	OrderTypeMarket = domain.OrderTypeMarket
	OrderTypeLimit  = domain.OrderTypeLimit
)

type OrderStatus = domain.OrderStatus

const (
	OrderStatusPending         = domain.OrderStatusPending
	OrderStatusReserved        = domain.OrderStatusReserved
	OrderStatusOpen            = domain.OrderStatusOpen
	OrderStatusPartiallyFilled = domain.OrderStatusPartiallyFilled
	OrderStatusFilled          = domain.OrderStatusFilled
	OrderStatusCancelled       = domain.OrderStatusCancelled
	OrderStatusRejected        = domain.OrderStatusRejected
	OrderStatusExpired         = domain.OrderStatusExpired
)

type TimeInForce = domain.TimeInForce

const (
	TimeInForceDay = domain.TimeInForceDay
	TimeInForceGTC = domain.TimeInForceGTC
	TimeInForceGTD = domain.TimeInForceGTD
)

type WalletOperationType = domain.WalletOperationType

const (
	WalletOperationReserve = domain.WalletOperationReserve
	WalletOperationRelease = domain.WalletOperationRelease
)

type WalletOperationStatus = domain.WalletOperationStatus

const (
	WalletOperationPending          = domain.WalletOperationPending
	WalletOperationProcessing       = domain.WalletOperationProcessing
	WalletOperationSucceeded        = domain.WalletOperationSucceeded
	WalletOperationPermanentFailure = domain.WalletOperationPermanentFailure
	WalletOperationCancelled        = domain.WalletOperationCancelled
)

type PortfolioOperationType = domain.PortfolioOperationType

const (
	PortfolioOperationReserve = domain.PortfolioOperationReserve
	PortfolioOperationRelease = domain.PortfolioOperationRelease
)

type PortfolioOperationStatus = domain.PortfolioOperationStatus

const (
	PortfolioOperationPending          = domain.PortfolioOperationPending
	PortfolioOperationProcessing       = domain.PortfolioOperationProcessing
	PortfolioOperationSucceeded        = domain.PortfolioOperationSucceeded
	PortfolioOperationPermanentFailure = domain.PortfolioOperationPermanentFailure
	PortfolioOperationCancelled        = domain.PortfolioOperationCancelled
)

type MatchingCommandStatus = domain.MatchingCommandStatus

const (
	MatchingCommandPending          = domain.MatchingCommandPending
	MatchingCommandProcessing       = domain.MatchingCommandProcessing
	MatchingCommandSucceeded        = domain.MatchingCommandSucceeded
	MatchingCommandPermanentFailure = domain.MatchingCommandPermanentFailure
	MatchingCommandCancelled        = domain.MatchingCommandCancelled
)

type SettlementTarget = domain.SettlementTarget

const (
	SettlementTargetWallet    = domain.SettlementTargetWallet
	SettlementTargetPortfolio = domain.SettlementTargetPortfolio
)

type SettlementOperationType = domain.SettlementOperationType

const (
	SettlementOperationBuy  = domain.SettlementOperationBuy
	SettlementOperationSell = domain.SettlementOperationSell
)

type SettlementOperationStatus = domain.SettlementOperationStatus

const (
	SettlementOperationPending          = domain.SettlementOperationPending
	SettlementOperationProcessing       = domain.SettlementOperationProcessing
	SettlementOperationSucceeded        = domain.SettlementOperationSucceeded
	SettlementOperationPermanentFailure = domain.SettlementOperationPermanentFailure
)

// Order is the PostgreSQL persistence record for orders.
type Order struct {
	ID                    uuid.UUID   `gorm:"type:uuid;primaryKey"`
	UserID                uuid.UUID   `gorm:"type:uuid;not null;index;uniqueIndex:uq_orders_user_idempotency,priority:1"`
	IdempotencyKey        string      `gorm:"type:varchar(100);not null;uniqueIndex:uq_orders_user_idempotency,priority:2"`
	RequestHash           string      `gorm:"type:varchar(64);not null"`
	Symbol                string      `gorm:"type:varchar(20);not null;index"`
	Side                  OrderSide   `gorm:"type:varchar(10);not null"`
	Type                  OrderType   `gorm:"type:varchar(10);not null"`
	TimeInForce           TimeInForce `gorm:"type:varchar(3);not null;default:GTC"`
	ExpireAt              *time.Time  `gorm:"type:timestamptz;index"`
	Status                OrderStatus `gorm:"type:varchar(20);not null;index"`
	Quantity              int64       `gorm:"not null"`
	FilledQuantity        int64       `gorm:"not null;default:0"`
	LimitPricePaise       *int64      `gorm:"default:null"`
	AverageFillPricePaise *int64      `gorm:"default:null"`
	ReservedCashPaise     int64       `gorm:"not null;default:0"`
	ReservedQuantity      int64       `gorm:"not null;default:0"`
	RejectCode            *string     `gorm:"type:varchar(100);default:null"`
	CreatedAt             time.Time
	UpdatedAt             time.Time
	AcceptedAt            *time.Time
	ClosedAt              *time.Time
	Version               int64 `gorm:"not null;default:1"`
}

func (o *Order) BeforeCreate(tx *gorm.DB) error {
	if o.ID == uuid.Nil {
		o.ID = uuid.New()
	}
	return nil
}

func (Order) TableName() string { return "orders" }

// Fill is the PostgreSQL record for one order-side execution fill.
type Fill struct {
	ID                   uuid.UUID  `gorm:"type:uuid;primaryKey"`
	ExecutionID          string     `gorm:"type:varchar(100);not null;uniqueIndex"`
	CanonicalExecutionID *uuid.UUID `gorm:"type:uuid;index"`
	OrderID              uuid.UUID  `gorm:"type:uuid;not null;index"`
	Quantity             int64      `gorm:"not null"`
	PricePaise           int64      `gorm:"not null"`
	ExecutedAt           time.Time  `gorm:"not null"`
	CreatedAt            time.Time
}

func (f *Fill) BeforeCreate(tx *gorm.DB) error {
	if f.ID == uuid.Nil {
		f.ID = uuid.New()
	}
	return nil
}

func (Fill) TableName() string { return "fills" }

type ExecutionEvent struct {
	ID            uuid.UUID `gorm:"type:uuid;primaryKey"`
	Symbol        string    `gorm:"type:varchar(20);not null;index"`
	BuyOrderID    uuid.UUID `gorm:"type:uuid;not null;index"`
	SellOrderID   uuid.UUID `gorm:"type:uuid;not null;index"`
	Quantity      int64     `gorm:"not null"`
	PricePaise    int64     `gorm:"not null"`
	NotionalPaise int64     `gorm:"not null"`
	ExecutedAt    time.Time `gorm:"type:timestamptz;not null"`
	CreatedAt     time.Time
}

func (e *ExecutionEvent) BeforeCreate(tx *gorm.DB) error {
	if e.ID == uuid.Nil {
		e.ID = uuid.New()
	}
	return nil
}

func (ExecutionEvent) TableName() string { return "execution_events" }

type ExecutionSettlementOperation struct {
	ID             uuid.UUID                 `gorm:"type:uuid;primaryKey"`
	ExecutionID    uuid.UUID                 `gorm:"type:uuid;not null;uniqueIndex:uq_execution_settlement_leg,priority:1;index:idx_execution_settlement_claim,priority:1"`
	OrderID        uuid.UUID                 `gorm:"type:uuid;not null;uniqueIndex:uq_execution_settlement_leg,priority:3;index"`
	UserID         uuid.UUID                 `gorm:"type:uuid;not null;index"`
	Target         SettlementTarget          `gorm:"type:varchar(12);not null;uniqueIndex:uq_execution_settlement_leg,priority:2;index:idx_execution_settlement_claim,priority:2"`
	Type           SettlementOperationType   `gorm:"column:operation_type;type:varchar(20);not null"`
	Symbol         string                    `gorm:"type:varchar(20);not null"`
	Side           OrderSide                 `gorm:"type:varchar(10);not null"`
	Quantity       int64                     `gorm:"not null"`
	PricePaise     int64                     `gorm:"not null"`
	AmountPaise    int64                     `gorm:"not null"`
	IdempotencyKey string                    `gorm:"type:varchar(120);not null;uniqueIndex"`
	Status         SettlementOperationStatus `gorm:"type:varchar(24);not null;index:idx_execution_settlement_claim,priority:3"`
	Attempts       int                       `gorm:"not null;default:0"`
	AvailableAt    time.Time                 `gorm:"type:timestamptz;not null;index:idx_execution_settlement_claim,priority:4"`
	LockedUntil    *time.Time                `gorm:"type:timestamptz"`
	ClaimToken     *uuid.UUID                `gorm:"type:uuid"`
	LastErrorCode  *string                   `gorm:"type:varchar(40)"`
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (o *ExecutionSettlementOperation) BeforeCreate(tx *gorm.DB) error {
	if o.ID == uuid.Nil {
		o.ID = uuid.New()
	}
	return nil
}

func (ExecutionSettlementOperation) TableName() string { return "execution_settlement_operations" }

type MatchingCommand struct {
	ID            uuid.UUID             `gorm:"type:uuid;primaryKey"`
	OrderID       uuid.UUID             `gorm:"type:uuid;not null;uniqueIndex:uq_matching_commands_order"`
	Symbol        string                `gorm:"type:varchar(20);not null"`
	PartitionID   int                   `gorm:"column:partition_id;type:integer;not null"`
	Status        MatchingCommandStatus `gorm:"type:varchar(24);not null;default:PENDING"`
	Attempts      int                   `gorm:"not null;default:0"`
	AvailableAt   time.Time             `gorm:"type:timestamptz;not null;default:clock_timestamp()"`
	ClaimedAt     *time.Time            `gorm:"type:timestamptz"`
	LockedUntil   *time.Time            `gorm:"type:timestamptz"`
	ClaimToken    *uuid.UUID            `gorm:"type:uuid"`
	LastErrorCode *string               `gorm:"type:varchar(40)"`
	FinishedAt    *time.Time            `gorm:"type:timestamptz"`
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func (c *MatchingCommand) BeforeCreate(tx *gorm.DB) error {
	if c.ID == uuid.Nil {
		c.ID = uuid.New()
	}
	return nil
}

func (MatchingCommand) TableName() string { return "matching_commands" }

type PartitionOwnership struct {
	PartitionID  int       `gorm:"primaryKey;autoIncrement:false"`
	OwnerID      *string   `gorm:"type:varchar(120)"`
	LeaseUntil   time.Time `gorm:"type:timestamptz;not null"`
	FencingToken int64     `gorm:"not null"`
	CreatedAt    time.Time `gorm:"type:timestamptz;not null"`
	UpdatedAt    time.Time `gorm:"type:timestamptz;not null"`
}

func (PartitionOwnership) TableName() string { return "partition_ownership" }

type WalletOperation struct {
	ID             uuid.UUID             `gorm:"type:uuid;primaryKey"`
	OrderID        uuid.UUID             `gorm:"type:uuid;not null;uniqueIndex:uq_wallet_operations_order_type,priority:1;index:idx_wallet_operations_claim,priority:1"`
	UserID         uuid.UUID             `gorm:"type:uuid;not null;index"`
	Type           WalletOperationType   `gorm:"column:operation_type;type:varchar(10);not null;uniqueIndex:uq_wallet_operations_order_type,priority:2"`
	Status         WalletOperationStatus `gorm:"type:varchar(24);not null;index:idx_wallet_operations_claim,priority:2"`
	AmountPaise    int64                 `gorm:"not null"`
	IdempotencyKey string                `gorm:"type:varchar(100);not null;uniqueIndex"`
	Attempts       int                   `gorm:"not null;default:0"`
	AvailableAt    time.Time             `gorm:"type:timestamptz;not null;index:idx_wallet_operations_claim,priority:3"`
	LockedUntil    *time.Time            `gorm:"type:timestamptz;index"`
	ClaimToken     *uuid.UUID            `gorm:"type:uuid"`
	LastErrorCode  *string               `gorm:"type:varchar(40)"`
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (o *WalletOperation) BeforeCreate(tx *gorm.DB) error {
	if o.ID == uuid.Nil {
		o.ID = uuid.New()
	}
	return nil
}

func (WalletOperation) TableName() string { return "wallet_operations" }

type PortfolioOperation struct {
	ID             uuid.UUID                `gorm:"type:uuid;primaryKey"`
	OrderID        uuid.UUID                `gorm:"type:uuid;not null;uniqueIndex:uq_portfolio_operations_order_type,priority:1;index:idx_portfolio_operations_claim,priority:1"`
	UserID         uuid.UUID                `gorm:"type:uuid;not null;index"`
	Type           PortfolioOperationType   `gorm:"column:operation_type;type:varchar(10);not null;uniqueIndex:uq_portfolio_operations_order_type,priority:2"`
	Status         PortfolioOperationStatus `gorm:"type:varchar(24);not null;index:idx_portfolio_operations_claim,priority:2"`
	Symbol         string                   `gorm:"type:varchar(20);not null"`
	Quantity       int64                    `gorm:"not null"`
	IdempotencyKey string                   `gorm:"type:varchar(100);not null;uniqueIndex"`
	Attempts       int                      `gorm:"not null;default:0"`
	AvailableAt    time.Time                `gorm:"type:timestamptz;not null;index:idx_portfolio_operations_claim,priority:3"`
	LockedUntil    *time.Time               `gorm:"type:timestamptz;index"`
	ClaimToken     *uuid.UUID               `gorm:"type:uuid"`
	LastErrorCode  *string                  `gorm:"type:varchar(40)"`
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (o *PortfolioOperation) BeforeCreate(tx *gorm.DB) error {
	if o.ID == uuid.Nil {
		o.ID = uuid.New()
	}
	return nil
}

func (PortfolioOperation) TableName() string { return "portfolio_operations" }

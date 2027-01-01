package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"gorm.io/gorm"
)

// ExecutionEvent is the canonical immutable record of one matched trade.
// ID is generated once by the matching command and reused for retries.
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

// ExecutionSettlementOperation is a durable outbox item for one trade leg and
// one downstream service. Dispatch is implemented in a later integration step.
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

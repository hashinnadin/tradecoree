package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"gorm.io/gorm"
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

// PortfolioOperation is the durable outbox command for reserving or releasing
// shares. The user identity and operation parameters come from Trading's DB.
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

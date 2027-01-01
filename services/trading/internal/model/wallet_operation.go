package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"gorm.io/gorm"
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

// WalletOperation is a durable outbox command sent to Wallet. It remains in
// Trading's database so requests can be retried safely after process restarts.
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

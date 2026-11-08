package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type TransactionType string

const (
	TransactionDeposit  TransactionType = "DEPOSIT"
	TransactionWithdraw TransactionType = "WITHDRAW"
	TransactionReserve  TransactionType = "RESERVE"
	TransactionRelease  TransactionType = "RELEASE"
	TransactionSettle   TransactionType = "SETTLE"
)

type TransactionStatus string

const (
	TransactionPending   TransactionStatus = "PENDING"
	TransactionCompleted TransactionStatus = "COMPLETED"
	TransactionFailed    TransactionStatus = "FAILED"
)

type WalletTransaction struct {
	ID             uuid.UUID         `gorm:"type:uuid;primaryKey"`
	WalletID       uuid.UUID         `gorm:"type:uuid;not null;index;uniqueIndex:idx_wallet_transactions_wallet_idempotency"`
	Type           TransactionType   `gorm:"type:varchar(20);not null"`
	Amount         int64             `gorm:"not null"`
	Status         TransactionStatus `gorm:"type:varchar(20);not null"`
	IdempotencyKey string            `gorm:"type:varchar(100);not null;uniqueIndex:idx_wallet_transactions_wallet_idempotency"`
	OrderID        *uuid.UUID        `gorm:"type:uuid;index"`
	CreatedAt      time.Time
}

func (t *WalletTransaction) BeforeCreate(tx *gorm.DB) error {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}

	return nil
}

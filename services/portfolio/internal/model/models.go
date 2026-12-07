package model

import (
	"time"

	"github.com/google/uuid"
)

type ReservationStatus string

const (
	ReservationStatusActive   ReservationStatus = "ACTIVE"
	ReservationStatusReleased ReservationStatus = "RELEASED"
)

type Holding struct {
	ID               uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID           uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:ux_holdings_user_symbol,priority:1"`
	Symbol           string    `gorm:"type:text;not null;uniqueIndex:ux_holdings_user_symbol,priority:2"`
	TotalQuantity    int64     `gorm:"not null"`
	ReservedQuantity int64     `gorm:"not null"`
	// AverageBuyPricePaise is cost basis only; future BUY fills should compute
	// round-half-up((old quantity*old cost + fill quantity*fill price)/new quantity)
	// using checked or big-integer arithmetic. Reservation operations never change it.
	AverageBuyPricePaise int64     `gorm:"not null;default:0"`
	Version              int64     `gorm:"not null"`
	CreatedAt            time.Time `gorm:"not null"`
	UpdatedAt            time.Time `gorm:"not null"`
}

func (Holding) TableName() string { return "holdings" }

type ShareReservation struct {
	OrderID           uuid.UUID         `gorm:"type:uuid;primaryKey"`
	UserID            uuid.UUID         `gorm:"type:uuid;not null;index"`
	Symbol            string            `gorm:"type:text;not null"`
	InitialQuantity   int64             `gorm:"not null"`
	ConsumedQuantity  int64             `gorm:"not null"`
	ReleasedQuantity  int64             `gorm:"not null"`
	RemainingQuantity int64             `gorm:"not null"`
	IdempotencyKey    string            `gorm:"type:text;not null;uniqueIndex"`
	Status            ReservationStatus `gorm:"type:text;not null"`
	CreatedAt         time.Time         `gorm:"not null"`
	UpdatedAt         time.Time         `gorm:"not null"`
}

func (ShareReservation) TableName() string { return "share_reservations" }

type HoldingsLedger struct {
	ID                    uint64    `gorm:"primaryKey;autoIncrement"`
	UserID                uuid.UUID `gorm:"type:uuid;not null;index:ix_holdings_ledger_user_created,priority:1"`
	Symbol                string    `gorm:"type:text;not null;index:ix_holdings_ledger_symbol_created,priority:1"`
	OrderID               uuid.UUID `gorm:"type:uuid;not null;index:ix_holdings_ledger_order"`
	OperationType         string    `gorm:"type:text;not null"`
	Quantity              int64     `gorm:"not null"`
	TotalQuantityDelta    int64     `gorm:"not null"`
	ReservedQuantityDelta int64     `gorm:"not null"`
	IdempotencyKey        string    `gorm:"type:text;not null;uniqueIndex"`
	CreatedAt             time.Time `gorm:"not null;index:ix_holdings_ledger_user_created,priority:2;index:ix_holdings_ledger_symbol_created,priority:2"`
}

func (HoldingsLedger) TableName() string { return "holdings_ledger" }

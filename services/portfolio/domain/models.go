package domain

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
	ID               uuid.UUID
	UserID           uuid.UUID
	Symbol           string
	TotalQuantity    int64
	ReservedQuantity int64
	// AverageBuyPricePaise is cost basis only; future BUY fills should compute
	// round-half-up((old quantity*old cost + fill quantity*fill price)/new quantity)
	// using checked or big-integer arithmetic. Reservation operations never change it.
	AverageBuyPricePaise int64
	Version              int64
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

type ShareReservation struct {
	OrderID           uuid.UUID
	UserID            uuid.UUID
	Symbol            string
	InitialQuantity   int64
	ConsumedQuantity  int64
	ReleasedQuantity  int64
	RemainingQuantity int64
	IdempotencyKey    string
	Status            ReservationStatus
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type HoldingsLedger struct {
	ID                    uint64
	UserID                uuid.UUID
	Symbol                string
	OrderID               uuid.UUID
	OperationType         string
	Quantity              int64
	TotalQuantityDelta    int64
	ReservedQuantityDelta int64
	IdempotencyKey        string
	CreatedAt             time.Time
}

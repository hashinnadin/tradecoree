package domain

import (
	"time"

	"github.com/google/uuid"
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

// WalletTransaction is an append-only business ledger entry. Amount is integer
// paise; OrderID is present for order-related reservation, release, and settle
// entries.
type WalletTransaction struct {
	ID             uuid.UUID
	WalletID       uuid.UUID
	Type           TransactionType
	Amount         int64
	Status         TransactionStatus
	IdempotencyKey string
	OrderID        *uuid.UUID
	CreatedAt      time.Time
}

// WalletReservation describes the reservation represented by a RESERVE ledger
// entry. The current schema stores no separate reservation table.
type WalletReservation struct {
	WalletID       uuid.UUID
	OrderID        uuid.UUID
	Amount         int64
	IdempotencyKey string
	CreatedAt      time.Time
}

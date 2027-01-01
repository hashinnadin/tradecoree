package domain

import (
	"time"

	"github.com/google/uuid"
)

type ExecutionEvent struct {
	ID            uuid.UUID
	Symbol        string
	BuyOrderID    uuid.UUID
	SellOrderID   uuid.UUID
	Quantity      int64
	PricePaise    int64
	NotionalPaise int64
	ExecutedAt    time.Time
	CreatedAt     time.Time
}

type SettlementTarget string

const (
	SettlementTargetWallet    SettlementTarget = "WALLET"
	SettlementTargetPortfolio SettlementTarget = "PORTFOLIO"
)

type SettlementOperationType string

const (
	SettlementOperationBuy  SettlementOperationType = "BUY_SETTLEMENT"
	SettlementOperationSell SettlementOperationType = "SELL_SETTLEMENT"
)

type SettlementOperationStatus string

const (
	SettlementOperationPending          SettlementOperationStatus = "PENDING"
	SettlementOperationProcessing       SettlementOperationStatus = "PROCESSING"
	SettlementOperationSucceeded        SettlementOperationStatus = "SUCCEEDED"
	SettlementOperationPermanentFailure SettlementOperationStatus = "PERMANENT_FAILURE"
)

type ExecutionSettlementOperation struct {
	ID             uuid.UUID
	ExecutionID    uuid.UUID
	OrderID        uuid.UUID
	UserID         uuid.UUID
	Target         SettlementTarget
	Type           SettlementOperationType
	Symbol         string
	Side           OrderSide
	Quantity       int64
	PricePaise     int64
	AmountPaise    int64
	IdempotencyKey string
	Status         SettlementOperationStatus
	Attempts       int
	AvailableAt    time.Time
	LockedUntil    *time.Time
	ClaimToken     *uuid.UUID
	LastErrorCode  *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type RecordedMatch struct {
	Event     ExecutionEvent
	BuyOrder  Order
	SellOrder Order
	Created   bool
}

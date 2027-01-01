package domain

import (
	"time"

	"github.com/google/uuid"
)

type WalletOperationType string

const (
	WalletOperationReserve WalletOperationType = "RESERVE"
	WalletOperationRelease WalletOperationType = "RELEASE"
)

type WalletOperationStatus string

const (
	WalletOperationPending          WalletOperationStatus = "PENDING"
	WalletOperationProcessing       WalletOperationStatus = "PROCESSING"
	WalletOperationSucceeded        WalletOperationStatus = "SUCCEEDED"
	WalletOperationPermanentFailure WalletOperationStatus = "PERMANENT_FAILURE"
	WalletOperationCancelled        WalletOperationStatus = "CANCELLED"
)

type WalletOperation struct {
	ID             uuid.UUID
	OrderID        uuid.UUID
	UserID         uuid.UUID
	Type           WalletOperationType
	Status         WalletOperationStatus
	AmountPaise    int64
	IdempotencyKey string
	Attempts       int
	AvailableAt    time.Time
	LockedUntil    *time.Time
	ClaimToken     *uuid.UUID
	LastErrorCode  *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type PortfolioOperationType string

const (
	PortfolioOperationReserve PortfolioOperationType = "RESERVE"
	PortfolioOperationRelease PortfolioOperationType = "RELEASE"
)

type PortfolioOperationStatus string

const (
	PortfolioOperationPending          PortfolioOperationStatus = "PENDING"
	PortfolioOperationProcessing       PortfolioOperationStatus = "PROCESSING"
	PortfolioOperationSucceeded        PortfolioOperationStatus = "SUCCEEDED"
	PortfolioOperationPermanentFailure PortfolioOperationStatus = "PERMANENT_FAILURE"
	PortfolioOperationCancelled        PortfolioOperationStatus = "CANCELLED"
)

type PortfolioOperation struct {
	ID             uuid.UUID
	OrderID        uuid.UUID
	UserID         uuid.UUID
	Type           PortfolioOperationType
	Status         PortfolioOperationStatus
	Symbol         string
	Quantity       int64
	IdempotencyKey string
	Attempts       int
	AvailableAt    time.Time
	LockedUntil    *time.Time
	ClaimToken     *uuid.UUID
	LastErrorCode  *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type MatchingCommandStatus string

const (
	MatchingCommandPending          MatchingCommandStatus = "PENDING"
	MatchingCommandProcessing       MatchingCommandStatus = "PROCESSING"
	MatchingCommandSucceeded        MatchingCommandStatus = "SUCCEEDED"
	MatchingCommandPermanentFailure MatchingCommandStatus = "PERMANENT_FAILURE"
	MatchingCommandCancelled        MatchingCommandStatus = "CANCELLED"
)

type MatchingCommand struct {
	ID            uuid.UUID
	OrderID       uuid.UUID
	Symbol        string
	PartitionID   int
	Status        MatchingCommandStatus
	Attempts      int
	AvailableAt   time.Time
	ClaimedAt     *time.Time
	LockedUntil   *time.Time
	ClaimToken    *uuid.UUID
	LastErrorCode *string
	FinishedAt    *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

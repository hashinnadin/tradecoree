package model

import "github.com/hashinnadin/TradeCore/services/wallet/domain"

// Compatibility aliases keep existing service and handler errors identical
// while domain becomes the canonical owner of Wallet business errors.
var (
	ErrInsufficientBalance        = domain.ErrInsufficientBalance
	ErrInsufficientReservedFunds  = domain.ErrInsufficientReservedFunds
	ErrWalletNotFound             = domain.ErrWalletNotFound
	ErrUserIDRequired             = domain.ErrUserIDRequired
	ErrInvalidWalletOrOrderID     = domain.ErrInvalidWalletOrOrderID
	ErrInvalidAmount              = domain.ErrInvalidAmount
	ErrInvalidReleaseAmount       = domain.ErrInvalidReleaseAmount
	ErrIdempotencyKeyRequired     = domain.ErrIdempotencyKeyRequired
	ErrIdempotencyKeyConflict     = domain.ErrIdempotencyKeyConflict
	ErrBalanceOverflow            = domain.ErrBalanceOverflow
	ErrReservedBalanceOverflow    = domain.ErrReservedBalanceOverflow
	ErrReleaseExceedsReservation  = domain.ErrReleaseExceedsReservation
	ErrReleasedExceedsReservation = domain.ErrReleasedExceedsReservation
	ErrDuplicateOrderReservation  = domain.ErrDuplicateOrderReservation
	ErrDuplicateSettlement        = domain.ErrDuplicateSettlement
)

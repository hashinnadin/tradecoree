package domain

import "errors"

var (
	ErrInsufficientBalance        = errors.New("insufficient available balance")
	ErrInsufficientReservedFunds  = errors.New("reserved balance is insufficient")
	ErrWalletNotFound             = errors.New("wallet not found")
	ErrUserIDRequired             = errors.New("user ID is required")
	ErrInvalidWalletOrOrderID     = errors.New("user ID and order ID are required")
	ErrInvalidAmount              = errors.New("amount must be greater than zero")
	ErrInvalidReleaseAmount       = errors.New("release amount must be greater than zero")
	ErrIdempotencyKeyRequired     = errors.New("idempotency key is required")
	ErrIdempotencyKeyConflict     = errors.New("idempotency key already used for a different request")
	ErrBalanceOverflow            = errors.New("wallet balance overflow")
	ErrReservedBalanceOverflow    = errors.New("reserved balance overflow")
	ErrReleaseExceedsReservation  = errors.New("release amount exceeds remaining reservation")
	ErrReleasedExceedsReservation = errors.New("released amount exceeds reserved amount")
	ErrDuplicateOrderReservation  = errors.New("order already has a funds reservation")
	ErrDuplicateSettlement        = errors.New("order has already been settled")
)

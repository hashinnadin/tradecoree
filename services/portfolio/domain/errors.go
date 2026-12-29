package domain

import "errors"

var (
	ErrInvalidInput        = errors.New("invalid request")
	ErrHoldingNotFound     = errors.New("holding not found")
	ErrReservationNotFound = errors.New("share reservation not found")
	ErrInsufficientShares  = errors.New("insufficient available shares")
	ErrIdempotencyConflict = errors.New("idempotency key conflicts with an existing operation")
	ErrReservationExists   = errors.New("order already has a different share reservation")
)

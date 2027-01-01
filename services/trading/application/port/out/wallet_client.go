package out

import (
	"context"

	"github.com/google/uuid"
)

type WalletReservationRequest struct {
	UserID         uuid.UUID
	OrderID        uuid.UUID
	AmountPaise    int64
	IdempotencyKey string
}

type WalletReleaseRequest struct {
	UserID         uuid.UUID
	OrderID        uuid.UUID
	AmountPaise    int64
	IdempotencyKey string
}

// WalletClient is an outbound application port. Implementations own gRPC and
// authentication details; the use case sees only transport-neutral values.
type WalletClient interface {
	ReserveFunds(context.Context, WalletReservationRequest) error
	ReleaseFunds(context.Context, WalletReleaseRequest) error
}

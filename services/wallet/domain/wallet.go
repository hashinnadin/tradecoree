package domain

import (
	"time"

	"github.com/google/uuid"
)

// Wallet is the business view of a user's virtual INR wallet. Monetary values
// are integer paise. DeletedAt is nil unless the wallet is soft-deleted.
type Wallet struct {
	ID               uuid.UUID
	UserID           uuid.UUID
	Currency         string
	AvailableBalance int64
	ReservedBalance  int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
	DeletedAt        *time.Time
}

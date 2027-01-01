package domain

import (
	"time"

	"github.com/google/uuid"
)

type Fill struct {
	ID                   uuid.UUID
	ExecutionID          string
	CanonicalExecutionID *uuid.UUID
	OrderID              uuid.UUID
	Quantity             int64
	PricePaise           int64
	ExecutedAt           time.Time
	CreatedAt            time.Time
}

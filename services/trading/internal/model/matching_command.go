package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"gorm.io/gorm"
)

type MatchingCommandStatus = domain.MatchingCommandStatus

const (
	MatchingCommandPending          = domain.MatchingCommandPending
	MatchingCommandProcessing       = domain.MatchingCommandProcessing
	MatchingCommandSucceeded        = domain.MatchingCommandSucceeded
	MatchingCommandPermanentFailure = domain.MatchingCommandPermanentFailure
	MatchingCommandCancelled        = domain.MatchingCommandCancelled
)

// MatchingCommand durably signals that an activated LIMIT order is ready for
// later Matching Engine processing. The order remains the source of truth.
type MatchingCommand struct {
	ID            uuid.UUID             `gorm:"type:uuid;primaryKey"`
	OrderID       uuid.UUID             `gorm:"type:uuid;not null;uniqueIndex:uq_matching_commands_order"`
	Symbol        string                `gorm:"type:varchar(20);not null"`
	PartitionID   int                   `gorm:"column:partition_id;type:integer;not null"`
	Status        MatchingCommandStatus `gorm:"type:varchar(24);not null;default:PENDING"`
	Attempts      int                   `gorm:"not null;default:0"`
	AvailableAt   time.Time             `gorm:"type:timestamptz;not null;default:clock_timestamp()"`
	ClaimedAt     *time.Time            `gorm:"type:timestamptz"`
	LockedUntil   *time.Time            `gorm:"type:timestamptz"`
	ClaimToken    *uuid.UUID            `gorm:"type:uuid"`
	LastErrorCode *string               `gorm:"type:varchar(40)"`
	FinishedAt    *time.Time            `gorm:"type:timestamptz"`
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func (c *MatchingCommand) BeforeCreate(tx *gorm.DB) error {
	if c.ID == uuid.Nil {
		c.ID = uuid.New()
	}
	return nil
}

func (MatchingCommand) TableName() string { return "matching_commands" }

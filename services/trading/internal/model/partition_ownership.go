package model

import (
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

// PartitionOwnership stores the current lease and fencing generation for a
// Matching Engine partition. OwnerID is nil while the partition is released.
type PartitionOwnership struct {
	PartitionID  int       `gorm:"primaryKey;autoIncrement:false"`
	OwnerID      *string   `gorm:"type:varchar(120)"`
	LeaseUntil   time.Time `gorm:"type:timestamptz;not null"`
	FencingToken int64     `gorm:"not null"`
	CreatedAt    time.Time `gorm:"type:timestamptz;not null"`
	UpdatedAt    time.Time `gorm:"type:timestamptz;not null"`
}

func (PartitionOwnership) TableName() string { return "partition_ownership" }

// ExecutionPartitionClaim identifies the owner authorized to persist an
// execution for one symbol partition.
type ExecutionPartitionClaim = domain.ExecutionPartitionClaim

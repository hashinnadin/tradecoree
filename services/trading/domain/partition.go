package domain

import "time"

type PartitionOwnership struct {
	PartitionID  int
	OwnerID      *string
	LeaseUntil   time.Time
	FencingToken int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type ExecutionPartitionClaim struct {
	PartitionID  int
	OwnerID      string
	FencingToken int64
}

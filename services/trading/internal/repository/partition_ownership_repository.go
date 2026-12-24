package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"gorm.io/gorm"
)

var (
	ErrInvalidPartitionLease = errors.New("partition ID, owner ID, and positive lease are required")
	ErrPartitionLeaseHeld    = errors.New("partition lease is held by another owner")
	ErrPartitionLeaseLost    = errors.New("partition lease is expired or owned by another fencing token")
)

type PartitionOwnershipRepository struct{ db *gorm.DB }

func NewPartitionOwnershipRepository(db *gorm.DB) *PartitionOwnershipRepository {
	return &PartitionOwnershipRepository{db: db}
}

// AcquirePartition atomically creates a lease or takes over an expired lease.
// Database time determines lease validity. A successful acquisition always
// advances the fencing token, including the first acquisition (token 1).
func (r *PartitionOwnershipRepository) AcquirePartition(
	ctx context.Context,
	partitionID int,
	ownerID string,
	lease time.Duration,
) (*model.PartitionOwnership, error) {
	ownerID = strings.TrimSpace(ownerID)
	if partitionID < 0 || ownerID == "" || lease <= 0 {
		return nil, ErrInvalidPartitionLease
	}

	var ownership model.PartitionOwnership
	result := r.db.WithContext(ctx).Raw(`
		INSERT INTO partition_ownership (
			partition_id, owner_id, lease_until, fencing_token, created_at, updated_at
		) VALUES (
			?, ?, clock_timestamp() + (? * interval '1 microsecond'), 1,
			clock_timestamp(), clock_timestamp()
		)
		ON CONFLICT (partition_id) DO UPDATE SET
			owner_id = EXCLUDED.owner_id,
			lease_until = EXCLUDED.lease_until,
			fencing_token = partition_ownership.fencing_token + 1,
			updated_at = clock_timestamp()
		WHERE partition_ownership.owner_id IS NULL
		   OR partition_ownership.lease_until <= clock_timestamp()
		RETURNING partition_id, owner_id, lease_until, fencing_token, created_at, updated_at
	`, partitionID, ownerID, lease.Microseconds()).Scan(&ownership)
	if result.Error != nil {
		return nil, fmt.Errorf("acquire partition %d: %w", partitionID, result.Error)
	}
	if result.RowsAffected != 1 {
		return nil, fmt.Errorf("acquire partition %d: %w", partitionID, ErrPartitionLeaseHeld)
	}
	return &ownership, nil
}

// RenewPartitionLease extends an active lease only for its current owner and
// fencing token. An already expired lease cannot be revived.
func (r *PartitionOwnershipRepository) RenewPartitionLease(
	ctx context.Context,
	partitionID int,
	ownerID string,
	fencingToken int64,
	lease time.Duration,
) error {
	ownerID = strings.TrimSpace(ownerID)
	if partitionID < 0 || ownerID == "" || fencingToken <= 0 || lease <= 0 {
		return ErrInvalidPartitionLease
	}
	result := r.db.WithContext(ctx).Model(&model.PartitionOwnership{}).
		Where(`partition_id = ? AND owner_id = ? AND fencing_token = ?
			AND lease_until > clock_timestamp()`, partitionID, ownerID, fencingToken).
		Updates(map[string]interface{}{
			"lease_until": gorm.Expr("clock_timestamp() + (? * interval '1 microsecond')", lease.Microseconds()),
			"updated_at":  gorm.Expr("clock_timestamp()"),
		})
	if result.Error != nil {
		return fmt.Errorf("renew partition %d lease: %w", partitionID, result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("renew partition %d lease: %w", partitionID, ErrPartitionLeaseLost)
	}
	return nil
}

// ReleasePartition releases an active lease without deleting its fencing
// generation. A later acquisition therefore cannot reuse an older token.
func (r *PartitionOwnershipRepository) ReleasePartition(
	ctx context.Context,
	partitionID int,
	ownerID string,
	fencingToken int64,
) error {
	ownerID = strings.TrimSpace(ownerID)
	if partitionID < 0 || ownerID == "" || fencingToken <= 0 {
		return ErrInvalidPartitionLease
	}
	result := r.db.WithContext(ctx).Model(&model.PartitionOwnership{}).
		Where("partition_id = ? AND owner_id = ? AND fencing_token = ? AND lease_until > clock_timestamp()",
			partitionID, ownerID, fencingToken).
		Updates(map[string]interface{}{
			"owner_id":    nil,
			"lease_until": gorm.Expr("clock_timestamp()"),
			"updated_at":  gorm.Expr("clock_timestamp()"),
		})
	if result.Error != nil {
		return fmt.Errorf("release partition %d lease: %w", partitionID, result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("release partition %d lease: %w", partitionID, ErrPartitionLeaseLost)
	}
	return nil
}

package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	repository "github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"gorm.io/gorm"
)

func TestPartitionOwnershipPostgresAcquireRenewReleaseAndTakeover(t *testing.T) {
	db := openTradingTestDatabase(t)
	repo := repository.NewPartitionOwnershipRepository(db)
	ctx := context.Background()
	partitionID := uniqueTestPartitionID()
	t.Cleanup(func() {
		if err := db.Where("partition_id = ?", partitionID).Delete(&model.PartitionOwnership{}).Error; err != nil {
			t.Errorf("clean partition ownership fixture: %v", err)
		}
	})

	first, err := repo.AcquirePartition(ctx, partitionID, "worker-a", time.Minute)
	if err != nil {
		t.Fatalf("first acquisition: %v", err)
	}
	if first.FencingToken != 1 || first.OwnerID == nil || *first.OwnerID != "worker-a" {
		t.Fatalf("first ownership = %+v, want worker-a with token 1", first)
	}
	if _, err := repo.AcquirePartition(ctx, partitionID, "worker-b", time.Minute); !errors.Is(err, repository.ErrPartitionLeaseHeld) {
		t.Fatalf("second owner acquisition error = %v, want lease held", err)
	}

	if err := repo.RenewPartitionLease(ctx, partitionID, "worker-a", first.FencingToken, time.Minute); err != nil {
		t.Fatalf("current owner renewal: %v", err)
	}
	if err := repo.RenewPartitionLease(ctx, partitionID, "worker-b", first.FencingToken, time.Minute); !errors.Is(err, repository.ErrPartitionLeaseLost) {
		t.Fatalf("stale owner renewal error = %v, want lease lost", err)
	}

	if err := db.Model(&model.PartitionOwnership{}).Where("partition_id = ?", partitionID).
		Update("lease_until", gorm.Expr("clock_timestamp() - interval '1 second'")).Error; err != nil {
		t.Fatalf("expire partition lease: %v", err)
	}
	if err := repo.RenewPartitionLease(ctx, partitionID, "worker-a", first.FencingToken, time.Minute); !errors.Is(err, repository.ErrPartitionLeaseLost) {
		t.Fatalf("expired lease renewal error = %v, want lease lost", err)
	}

	second, err := repo.AcquirePartition(ctx, partitionID, "worker-b", time.Minute)
	if err != nil {
		t.Fatalf("take over expired lease: %v", err)
	}
	if second.FencingToken != first.FencingToken+1 || second.OwnerID == nil || *second.OwnerID != "worker-b" {
		t.Fatalf("takeover ownership = %+v, want worker-b and incremented token", second)
	}
	if err := repo.ReleasePartition(ctx, partitionID, "worker-a", first.FencingToken); !errors.Is(err, repository.ErrPartitionLeaseLost) {
		t.Fatalf("stale owner release error = %v, want lease lost", err)
	}
	if err := repo.ReleasePartition(ctx, partitionID, "worker-b", second.FencingToken); err != nil {
		t.Fatalf("current owner release: %v", err)
	}

	third, err := repo.AcquirePartition(ctx, partitionID, "worker-c", time.Minute)
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	if third.FencingToken != second.FencingToken+1 {
		t.Fatalf("post-release fencing token = %d, want %d", third.FencingToken, second.FencingToken+1)
	}
}

func TestPartitionOwnershipPostgresConcurrentAcquisitionHasSingleOwner(t *testing.T) {
	db := openTradingTestDatabase(t)
	repo := repository.NewPartitionOwnershipRepository(db)
	ctx := context.Background()
	partitionID := uniqueTestPartitionID()
	t.Cleanup(func() {
		if err := db.Where("partition_id = ?", partitionID).Delete(&model.PartitionOwnership{}).Error; err != nil {
			t.Errorf("clean concurrent partition fixture: %v", err)
		}
	})

	const workers = 12
	var wait sync.WaitGroup
	var mu sync.Mutex
	successes, held, unexpected := 0, 0, []error{}
	for i := 0; i < workers; i++ {
		owner := "worker-" + uuid.NewString()
		wait.Add(1)
		go func() {
			defer wait.Done()
			ownership, err := repo.AcquirePartition(ctx, partitionID, owner, time.Minute)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil && ownership != nil:
				successes++
			case errors.Is(err, repository.ErrPartitionLeaseHeld):
				held++
			default:
				unexpected = append(unexpected, err)
			}
		}()
	}
	wait.Wait()
	if successes != 1 || held != workers-1 || len(unexpected) != 0 {
		t.Fatalf("concurrent acquisitions: successes=%d held=%d unexpected=%v", successes, held, unexpected)
	}
}

func uniqueTestPartitionID() int {
	return 100000 + int(time.Now().UnixNano()%1000000000)
}

package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/domain/matching/partition"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrMatchingCommandClaimLost = domain.ErrMatchingCommandClaimLost
var ErrMatchingCommandPartitionOwnershipLost = ErrPartitionLeaseLost

var matchingCommandPartitionMapper = partition.NewDefaultMapper()

type MatchingCommandRepository struct{ db *gorm.DB }

func NewMatchingCommandRepository(db *gorm.DB) *MatchingCommandRepository {
	return &MatchingCommandRepository{db: db}
}

// ClaimNext claims the oldest available command in a partition owned by the
// supplied active fencing claim. Expired processing leases are reclaimable,
// and the new command token fences off the previous claimant.
func (r *MatchingCommandRepository) ClaimNext(
	ctx context.Context,
	partitionID int,
	ownerID string,
	fencingToken int64,
	lease time.Duration,
) (*model.MatchingCommand, error) {
	ownerID = strings.TrimSpace(ownerID)
	if partitionID < 0 || partitionID >= matchingCommandPartitionMapper.PartitionCount() || ownerID == "" || fencingToken <= 0 {
		return nil, ErrInvalidPartitionLease
	}
	if lease <= 0 {
		return nil, errors.New("matching command lease must be positive")
	}
	var claimed *model.MatchingCommand
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock ownership first, matching RecordMatch's partition-first lock
		// order. Check lease time only after acquiring the row lock so time spent
		// waiting for a previous holder cannot make an expired lease look active.
		var ownership model.PartitionOwnership
		ownershipErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&ownership, "partition_id = ?", partitionID).Error
		if errors.Is(ownershipErr, gorm.ErrRecordNotFound) {
			return ErrMatchingCommandPartitionOwnershipLost
		}
		if ownershipErr != nil {
			return fmt.Errorf("lock matching partition ownership: %w", ownershipErr)
		}
		var leaseActive bool
		if err := tx.Raw("SELECT lease_until > clock_timestamp() FROM partition_ownership WHERE partition_id = ?", partitionID).
			Scan(&leaseActive).Error; err != nil {
			return fmt.Errorf("validate matching partition lease time: %w", err)
		}
		if ownership.OwnerID == nil || *ownership.OwnerID != ownerID || ownership.FencingToken != fencingToken || !leaseActive {
			return ErrMatchingCommandPartitionOwnershipLost
		}

		var command model.MatchingCommand
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where(`partition_id = ? AND ((status = ? AND available_at <= clock_timestamp()) OR
				(status = ? AND locked_until IS NOT NULL AND locked_until <= clock_timestamp()))`,
				partitionID, model.MatchingCommandPending, model.MatchingCommandProcessing).
			Order("available_at ASC").Order("created_at ASC").Order("id ASC").
			First(&command).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("select matching command to claim: %w", err)
		}

		token := uuid.New()
		result := tx.Model(&model.MatchingCommand{}).Where("id = ? AND partition_id = ?", command.ID, partitionID).Updates(map[string]interface{}{
			"status":      model.MatchingCommandProcessing,
			"attempts":    gorm.Expr("attempts + 1"),
			"claim_token": token,
			"claimed_at":  gorm.Expr("clock_timestamp()"),
			"locked_until": gorm.Expr(
				"clock_timestamp() + (? * interval '1 microsecond')", lease.Microseconds(),
			),
			"updated_at": gorm.Expr("clock_timestamp()"),
		})
		if result.Error != nil {
			return fmt.Errorf("claim matching command: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return errors.New("matching command claim affected no rows")
		}

		if err := tx.First(&command, "id = ?", command.ID).Error; err != nil {
			return fmt.Errorf("reload claimed matching command: %w", err)
		}
		claimed = &command
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

func (r *MatchingCommandRepository) Complete(ctx context.Context, command *model.MatchingCommand) error {
	if err := validateMatchingCommandClaim(command); err != nil {
		return err
	}
	result := r.db.WithContext(ctx).Model(&model.MatchingCommand{}).
		Where("id = ? AND status = ? AND claim_token = ? AND locked_until > clock_timestamp()", command.ID, model.MatchingCommandProcessing, *command.ClaimToken).
		Updates(map[string]interface{}{
			"status":       model.MatchingCommandSucceeded,
			"finished_at":  gorm.Expr("clock_timestamp()"),
			"locked_until": nil,
			"claim_token":  nil,
			"updated_at":   gorm.Expr("clock_timestamp()"),
		})
	if result.Error != nil {
		return fmt.Errorf("complete matching command: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrMatchingCommandClaimLost
	}
	return nil
}

func (r *MatchingCommandRepository) Retry(ctx context.Context, command *model.MatchingCommand, errorCode string, delay time.Duration) error {
	if err := validateMatchingCommandClaim(command); err != nil {
		return err
	}
	if delay < 0 {
		return errors.New("matching command retry delay must not be negative")
	}
	result := r.db.WithContext(ctx).Model(&model.MatchingCommand{}).
		Where("id = ? AND status = ? AND claim_token = ? AND locked_until > clock_timestamp()", command.ID, model.MatchingCommandProcessing, *command.ClaimToken).
		Updates(map[string]interface{}{
			"status":          model.MatchingCommandPending,
			"available_at":    gorm.Expr("clock_timestamp() + (? * interval '1 microsecond')", delay.Microseconds()),
			"locked_until":    nil,
			"claim_token":     nil,
			"last_error_code": errorCode,
			"updated_at":      gorm.Expr("clock_timestamp()"),
		})
	if result.Error != nil {
		return fmt.Errorf("schedule matching command retry: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrMatchingCommandClaimLost
	}
	return nil
}

func (r *MatchingCommandRepository) Fail(ctx context.Context, command *model.MatchingCommand, errorCode string) error {
	if err := validateMatchingCommandClaim(command); err != nil {
		return err
	}
	result := r.db.WithContext(ctx).Model(&model.MatchingCommand{}).
		Where("id = ? AND status = ? AND claim_token = ? AND locked_until > clock_timestamp()", command.ID, model.MatchingCommandProcessing, *command.ClaimToken).
		Updates(map[string]interface{}{
			"status":          model.MatchingCommandPermanentFailure,
			"finished_at":     gorm.Expr("clock_timestamp()"),
			"locked_until":    nil,
			"claim_token":     nil,
			"last_error_code": errorCode,
			"updated_at":      gorm.Expr("clock_timestamp()"),
		})
	if result.Error != nil {
		return fmt.Errorf("fail matching command: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrMatchingCommandClaimLost
	}
	return nil
}

func validateMatchingCommandClaim(command *model.MatchingCommand) error {
	if command == nil || command.ID == uuid.Nil || command.ClaimToken == nil || *command.ClaimToken == uuid.Nil {
		return errors.New("a valid claimed matching command is required")
	}
	return nil
}

// createMatchingCommand is called only inside the transaction that activates
// the order. A failed insert therefore rolls back OPEN and reservation state.
func createMatchingCommand(tx *gorm.DB, order *model.Order) error {
	if order == nil || order.ID == uuid.Nil || order.Status != model.OrderStatusOpen ||
		order.Type != model.OrderTypeLimit || strings.TrimSpace(order.Symbol) == "" || order.Quantity <= 0 ||
		order.FilledQuantity < 0 || order.FilledQuantity > order.Quantity ||
		order.LimitPricePaise == nil || *order.LimitPricePaise <= 0 {
		return errors.New("a valid OPEN LIMIT order is required for a matching command")
	}
	switch order.Side {
	case model.OrderSideBuy:
		if order.ReservedCashPaise <= 0 || order.Quantity > order.ReservedCashPaise / *order.LimitPricePaise {
			return errors.New("LIMIT BUY order has no sufficient Wallet reservation")
		}
	case model.OrderSideSell:
		if order.ReservedQuantity < order.Quantity-order.FilledQuantity {
			return errors.New("LIMIT SELL order has no sufficient Portfolio reservation")
		}
	default:
		return errors.New("matching command order side must be BUY or SELL")
	}

	partitionID, err := matchingCommandPartitionMapper.PartitionID(order.Symbol)
	if err != nil {
		return fmt.Errorf("map order symbol to matching partition: %w", err)
	}

	return tx.Create(&model.MatchingCommand{
		ID:          uuid.New(),
		OrderID:     order.ID,
		Symbol:      order.Symbol,
		PartitionID: partitionID,
		Status:      model.MatchingCommandPending,
	}).Error
}

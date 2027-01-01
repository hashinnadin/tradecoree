package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrPortfolioOperationClaimLost = domain.ErrPortfolioOperationClaimLost

type PortfolioOperationRepository struct{ db *gorm.DB }

func NewPortfolioOperationRepository(db *gorm.DB) *PortfolioOperationRepository {
	return &PortfolioOperationRepository{db: db}
}

func (r *PortfolioOperationRepository) ClaimNext(ctx context.Context, lease time.Duration) (*model.PortfolioOperation, error) {
	if lease <= 0 {
		return nil, errors.New("portfolio operation lease must be positive")
	}
	var claimed *model.PortfolioOperation
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var operation model.PortfolioOperation
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where(`(status = ? AND available_at <= clock_timestamp()) OR
				(status = ? AND locked_until IS NOT NULL AND locked_until <= clock_timestamp())`,
				model.PortfolioOperationPending, model.PortfolioOperationProcessing).
			Order("available_at ASC").Order("created_at ASC").Order("id ASC").First(&operation).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("select Portfolio operation to claim: %w", err)
		}
		token := uuid.New()
		result := tx.Model(&model.PortfolioOperation{}).Where("id = ?", operation.ID).Updates(map[string]interface{}{
			"status": model.PortfolioOperationProcessing, "attempts": gorm.Expr("attempts + 1"), "claim_token": token,
			"locked_until": gorm.Expr("clock_timestamp() + (? * interval '1 microsecond')", lease.Microseconds()),
			"updated_at":   gorm.Expr("clock_timestamp()"),
		})
		if result.Error != nil {
			return fmt.Errorf("claim Portfolio operation: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return errors.New("Portfolio operation claim affected no rows")
		}
		operation.Status, operation.Attempts, operation.ClaimToken = model.PortfolioOperationProcessing, operation.Attempts+1, &token
		claimed = &operation
		return nil
	})
	return claimed, err
}

func (r *PortfolioOperationRepository) Retry(ctx context.Context, operation *model.PortfolioOperation, code string, delay time.Duration) error {
	if operation == nil || operation.ClaimToken == nil || delay < 0 {
		return errors.New("valid claimed operation and nonnegative delay are required")
	}
	result := r.db.WithContext(ctx).Model(&model.PortfolioOperation{}).
		Where("id = ? AND status = ? AND claim_token = ?", operation.ID, model.PortfolioOperationProcessing, *operation.ClaimToken).
		Updates(map[string]interface{}{"status": model.PortfolioOperationPending,
			"available_at": gorm.Expr("clock_timestamp() + (? * interval '1 microsecond')", delay.Microseconds()),
			"locked_until": nil, "claim_token": nil, "last_error_code": code, "updated_at": gorm.Expr("clock_timestamp()")})
	if result.Error != nil {
		return fmt.Errorf("schedule Portfolio operation retry: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrPortfolioOperationClaimLost
	}
	return nil
}

func (r *PortfolioOperationRepository) CompleteReservation(ctx context.Context, operation *model.PortfolioOperation) error {
	if operation == nil || operation.ClaimToken == nil || operation.Type != model.PortfolioOperationReserve {
		return errors.New("a claimed Portfolio reservation is required")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, "id = ?", operation.OrderID).Error; err != nil {
			return fmt.Errorf("lock order after Portfolio reservation: %w", err)
		}
		var completed model.PortfolioOperation
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&completed, "id = ?", operation.ID).Error; err != nil {
			return fmt.Errorf("load Portfolio reservation operation: %w", err)
		}
		if completed.Status == model.PortfolioOperationSucceeded {
			if completed.OrderID != operation.OrderID || completed.UserID != operation.UserID ||
				completed.Type != operation.Type || completed.Symbol != operation.Symbol ||
				completed.Quantity != operation.Quantity || completed.IdempotencyKey != operation.IdempotencyKey {
				return errors.New("completed Portfolio reservation does not match retry")
			}
			return nil
		}
		var stored model.PortfolioOperation
		if err := lockPortfolioOperation(tx, operation, &stored); err != nil {
			return err
		}
		if err := markPortfolioOperationSucceeded(tx, stored.ID, *operation.ClaimToken); err != nil {
			return err
		}
		switch order.Status {
		case model.OrderStatusPending:
			if err := model.ValidateOrderStatusTransition(order.Status, model.OrderStatusReserved); err != nil {
				return err
			}
			var active bool
			if err := tx.Raw("SELECT expire_at IS NULL OR expire_at > clock_timestamp() FROM orders WHERE id = ?", order.ID).Scan(&active).Error; err != nil {
				return fmt.Errorf("check order before marking reserved: %w", err)
			}
			if active {
				result := tx.Model(&model.Order{}).Where("id = ? AND status = ? AND version = ?", order.ID, order.Status, order.Version).
					Updates(map[string]interface{}{"status": model.OrderStatusReserved, "reserved_quantity": stored.Quantity, "updated_at": gorm.Expr("clock_timestamp()"), "version": gorm.Expr("version + 1")})
				if result.Error != nil {
					return fmt.Errorf("mark SELL order reserved: %w", result.Error)
				}
				if result.RowsAffected != 1 {
					return errors.New("order changed while completing Portfolio reservation")
				}
				order.Status, order.ReservedQuantity = model.OrderStatusReserved, stored.Quantity
				order.Version++
				if err := activateReservedOrder(tx, &order); err != nil {
					return err
				}
				if order.Status != model.OrderStatusOpen {
					return enqueuePortfolioRelease(tx, &order)
				}
				return nil
			}
			if err := model.ValidateOrderStatusTransition(order.Status, model.OrderStatusExpired); err != nil {
				return err
			}
			result := tx.Model(&model.Order{}).Where("id = ? AND status = ? AND version = ?", order.ID, order.Status, order.Version).
				Updates(map[string]interface{}{"status": model.OrderStatusExpired, "reserved_quantity": stored.Quantity,
					"closed_at": gorm.Expr("clock_timestamp()"), "updated_at": gorm.Expr("clock_timestamp()"), "version": gorm.Expr("version + 1")})
			if result.Error != nil {
				return fmt.Errorf("expire order after late Portfolio reservation: %w", result.Error)
			}
			if result.RowsAffected != 1 {
				return errors.New("order changed while applying late Portfolio reservation")
			}
			order.Status, order.ReservedQuantity = model.OrderStatusExpired, stored.Quantity
		case model.OrderStatusReserved:
			if order.ReservedQuantity != stored.Quantity {
				return errors.New("stored share reservation does not match Portfolio operation")
			}
			if err := activateReservedOrder(tx, &order); err != nil {
				return err
			}
		case model.OrderStatusCancelled, model.OrderStatusExpired, model.OrderStatusRejected:
			result := tx.Model(&model.Order{}).Where("id = ? AND status = ? AND version = ?", order.ID, order.Status, order.Version).
				Updates(map[string]interface{}{"reserved_quantity": stored.Quantity, "updated_at": gorm.Expr("clock_timestamp()"), "version": gorm.Expr("version + 1")})
			if result.Error != nil {
				return fmt.Errorf("record late Portfolio reservation: %w", result.Error)
			}
			if result.RowsAffected != 1 {
				return errors.New("order changed while recording late Portfolio reservation")
			}
			order.ReservedQuantity = stored.Quantity
		default:
			return fmt.Errorf("unexpected order status after Portfolio reservation: %s", order.Status)
		}
		if order.Status != model.OrderStatusOpen {
			return enqueuePortfolioRelease(tx, &order)
		}
		return nil
	})
}

func (r *PortfolioOperationRepository) FailReservation(ctx context.Context, operation *model.PortfolioOperation, errorCode, rejectCode string) error {
	if operation == nil || operation.ClaimToken == nil || operation.Type != model.PortfolioOperationReserve {
		return errors.New("a claimed Portfolio reservation is required")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, "id = ?", operation.OrderID).Error; err != nil {
			return fmt.Errorf("lock order after Portfolio reservation rejection: %w", err)
		}
		var stored model.PortfolioOperation
		if err := lockPortfolioOperation(tx, operation, &stored); err != nil {
			return err
		}
		if err := tx.Model(&model.PortfolioOperation{}).Where("id = ? AND claim_token = ?", stored.ID, *operation.ClaimToken).
			Updates(map[string]interface{}{"status": model.PortfolioOperationPermanentFailure, "locked_until": nil, "claim_token": nil, "last_error_code": errorCode, "updated_at": gorm.Expr("clock_timestamp()")}).Error; err != nil {
			return fmt.Errorf("mark Portfolio reservation permanently failed: %w", err)
		}
		if order.Status != model.OrderStatusPending {
			return nil
		}
		var active bool
		if err := tx.Raw("SELECT expire_at IS NULL OR expire_at > clock_timestamp() FROM orders WHERE id = ?", order.ID).Scan(&active).Error; err != nil {
			return err
		}
		status := model.OrderStatusRejected
		if !active {
			status = model.OrderStatusExpired
		}
		updates := map[string]interface{}{"status": status, "closed_at": gorm.Expr("clock_timestamp()"), "updated_at": gorm.Expr("clock_timestamp()"), "version": gorm.Expr("version + 1")}
		if status == model.OrderStatusRejected {
			updates["reject_code"] = rejectCode
		}
		result := tx.Model(&model.Order{}).Where("id = ? AND status = ? AND version = ?", order.ID, order.Status, order.Version).Updates(updates)
		if result.Error != nil {
			return fmt.Errorf("reject order after Portfolio reservation failure: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return errors.New("order changed while applying Portfolio reservation failure")
		}
		return nil
	})
}

func (r *PortfolioOperationRepository) CompleteRelease(ctx context.Context, operation *model.PortfolioOperation) error {
	if operation == nil || operation.ClaimToken == nil || operation.Type != model.PortfolioOperationRelease {
		return errors.New("a claimed Portfolio release is required")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, "id = ?", operation.OrderID).Error; err != nil {
			return fmt.Errorf("lock order after Portfolio release: %w", err)
		}
		var stored model.PortfolioOperation
		if err := lockPortfolioOperation(tx, operation, &stored); err != nil {
			return err
		}
		if err := markPortfolioOperationSucceeded(tx, stored.ID, *operation.ClaimToken); err != nil {
			return err
		}
		if order.ReservedQuantity == 0 {
			return nil
		}
		result := tx.Model(&model.Order{}).Where("id = ? AND reserved_quantity = ?", order.ID, stored.Quantity).
			Updates(map[string]interface{}{"reserved_quantity": 0, "updated_at": gorm.Expr("clock_timestamp()"), "version": gorm.Expr("version + 1")})
		if result.Error != nil {
			return fmt.Errorf("clear released share reservation: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return errors.New("share reservation changed while completing Portfolio release")
		}
		return nil
	})
}

func (r *PortfolioOperationRepository) FailPermanently(ctx context.Context, operation *model.PortfolioOperation, code string) error {
	if operation == nil || operation.ClaimToken == nil {
		return errors.New("a claimed Portfolio operation is required")
	}
	result := r.db.WithContext(ctx).Model(&model.PortfolioOperation{}).Where("id = ? AND status = ? AND claim_token = ?", operation.ID, model.PortfolioOperationProcessing, *operation.ClaimToken).
		Updates(map[string]interface{}{"status": model.PortfolioOperationPermanentFailure, "locked_until": nil, "claim_token": nil, "last_error_code": code, "updated_at": gorm.Expr("clock_timestamp()")})
	if result.Error != nil {
		return fmt.Errorf("mark Portfolio operation permanently failed: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrPortfolioOperationClaimLost
	}
	return nil
}

func lockPortfolioOperation(tx *gorm.DB, claim *model.PortfolioOperation, stored *model.PortfolioOperation) error {
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND status = ? AND claim_token = ?", claim.ID, model.PortfolioOperationProcessing, *claim.ClaimToken).First(stored).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrPortfolioOperationClaimLost
	}
	if err != nil {
		return fmt.Errorf("lock claimed Portfolio operation: %w", err)
	}
	return nil
}

func markPortfolioOperationSucceeded(tx *gorm.DB, id, token uuid.UUID) error {
	result := tx.Model(&model.PortfolioOperation{}).Where("id = ? AND claim_token = ?", id, token).
		Updates(map[string]interface{}{"status": model.PortfolioOperationSucceeded, "locked_until": nil, "claim_token": nil, "last_error_code": nil, "updated_at": gorm.Expr("clock_timestamp()")})
	if result.Error != nil {
		return fmt.Errorf("complete Portfolio operation: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrPortfolioOperationClaimLost
	}
	return nil
}

func enqueuePortfolioRelease(tx *gorm.DB, order *model.Order) error {
	if order == nil || order.ReservedQuantity <= 0 {
		return nil
	}
	op := model.PortfolioOperation{OrderID: order.ID, UserID: order.UserID, Type: model.PortfolioOperationRelease,
		Status: model.PortfolioOperationPending, Symbol: order.Symbol, Quantity: order.ReservedQuantity,
		IdempotencyKey: "order:" + order.ID.String() + ":portfolio-release", AvailableAt: time.Now().UTC()}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "order_id"}, {Name: "operation_type"}}, DoNothing: true}).Create(&op).Error; err != nil {
		return fmt.Errorf("enqueue Portfolio share release: %w", err)
	}
	return nil
}

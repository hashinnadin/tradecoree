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

type WalletOperationRepository struct{ db *gorm.DB }

func NewWalletOperationRepository(db *gorm.DB) *WalletOperationRepository {
	return &WalletOperationRepository{db: db}
}

// ClaimNext uses a row lock with SKIP LOCKED and a lease. Multiple service
// replicas therefore claim different operations; expired leases recover work
// abandoned by a crashed worker.
func (r *WalletOperationRepository) ClaimNext(ctx context.Context, lease time.Duration) (*model.WalletOperation, error) {
	if lease <= 0 {
		return nil, errors.New("wallet operation lease must be positive")
	}
	var claimed *model.WalletOperation
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var operation model.WalletOperation
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where(`(status = ? AND available_at <= clock_timestamp()) OR
				(status = ? AND locked_until IS NOT NULL AND locked_until <= clock_timestamp())`,
				model.WalletOperationPending, model.WalletOperationProcessing).
			Order("available_at ASC").Order("created_at ASC").Order("id ASC").
			First(&operation).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("select wallet operation to claim: %w", err)
		}
		token := uuid.New()
		result := tx.Model(&model.WalletOperation{}).Where("id = ?", operation.ID).Updates(map[string]interface{}{
			"status":      model.WalletOperationProcessing,
			"attempts":    gorm.Expr("attempts + 1"),
			"claim_token": token,
			"locked_until": gorm.Expr(
				"clock_timestamp() + (? * interval '1 microsecond')",
				lease.Microseconds(),
			),
			"updated_at": gorm.Expr("clock_timestamp()"),
		})
		if result.Error != nil {
			return fmt.Errorf("claim wallet operation: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return errors.New("wallet operation claim unexpectedly affected no rows")
		}
		operation.Status = model.WalletOperationProcessing
		operation.Attempts++
		operation.ClaimToken = &token
		claimed = &operation
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

func (r *WalletOperationRepository) Retry(ctx context.Context, operation *model.WalletOperation, errorCode string, delay time.Duration) error {
	if operation == nil || operation.ClaimToken == nil || delay < 0 {
		return errors.New("valid claimed operation and nonnegative delay are required")
	}
	result := r.db.WithContext(ctx).Model(&model.WalletOperation{}).
		Where("id = ? AND status = ? AND claim_token = ?", operation.ID, model.WalletOperationProcessing, *operation.ClaimToken).
		Updates(map[string]interface{}{
			"status":          model.WalletOperationPending,
			"available_at":    gorm.Expr("clock_timestamp() + (? * interval '1 microsecond')", delay.Microseconds()),
			"locked_until":    nil,
			"claim_token":     nil,
			"last_error_code": errorCode,
			"updated_at":      gorm.Expr("clock_timestamp()"),
		})
	if result.Error != nil {
		return fmt.Errorf("schedule wallet operation retry: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrWalletOperationClaimLost
	}
	return nil
}

var ErrWalletOperationClaimLost = domain.ErrWalletOperationClaimLost

func (r *WalletOperationRepository) CompleteReservation(ctx context.Context, operation *model.WalletOperation) error {
	if operation == nil || operation.ClaimToken == nil || operation.Type != model.WalletOperationReserve {
		return errors.New("a claimed reservation operation is required")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&order, "id = ?", operation.OrderID).Error; err != nil {
			return fmt.Errorf("lock order after wallet reservation: %w", err)
		}
		var completed model.WalletOperation
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&completed, "id = ?", operation.ID).Error; err != nil {
			return fmt.Errorf("load wallet reservation operation: %w", err)
		}
		if completed.Status == model.WalletOperationSucceeded {
			if completed.OrderID != operation.OrderID || completed.UserID != operation.UserID ||
				completed.Type != operation.Type || completed.AmountPaise != operation.AmountPaise ||
				completed.IdempotencyKey != operation.IdempotencyKey {
				return errors.New("completed Wallet reservation does not match retry")
			}
			return nil
		}
		var stored model.WalletOperation
		if err := lockClaimedOperation(tx, operation, &stored); err != nil {
			return err
		}

		updates := map[string]interface{}{
			"status":          model.WalletOperationSucceeded,
			"locked_until":    nil,
			"claim_token":     nil,
			"last_error_code": nil,
			"updated_at":      gorm.Expr("clock_timestamp()"),
		}
		if err := tx.Model(&model.WalletOperation{}).
			Where("id = ? AND claim_token = ?", stored.ID, *operation.ClaimToken).Updates(updates).Error; err != nil {
			return fmt.Errorf("complete wallet reservation operation: %w", err)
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
				result := tx.Model(&model.Order{}).Where("id = ? AND status = ? AND version = ?", order.ID, model.OrderStatusPending, order.Version).
					Updates(map[string]interface{}{
						"status":              model.OrderStatusReserved,
						"reserved_cash_paise": stored.AmountPaise,
						"updated_at":          gorm.Expr("clock_timestamp()"),
						"version":             gorm.Expr("version + 1"),
					})
				if result.Error != nil {
					return fmt.Errorf("mark order reserved: %w", result.Error)
				}
				if result.RowsAffected != 1 {
					return errors.New("order changed while completing wallet reservation")
				}
				order.Status = model.OrderStatusReserved
				order.ReservedCashPaise = stored.AmountPaise
				order.Version++
				if err := activateReservedOrder(tx, &order); err != nil {
					return err
				}
				if order.Status != model.OrderStatusOpen {
					return enqueueReleaseOperation(tx, &order, "expired-reservation-compensation")
				}
				return nil
			}
			if err := model.ValidateOrderStatusTransition(order.Status, model.OrderStatusExpired); err != nil {
				return err
			}
			expired := tx.Model(&model.Order{}).Where("id = ? AND status = ? AND version = ?", order.ID, order.Status, order.Version).
				Updates(map[string]interface{}{
					"status":              model.OrderStatusExpired,
					"reserved_cash_paise": stored.AmountPaise,
					"closed_at":           gorm.Expr("clock_timestamp()"),
					"updated_at":          gorm.Expr("clock_timestamp()"),
					"version":             gorm.Expr("version + 1"),
				})
			if expired.Error != nil {
				return fmt.Errorf("expire order after late reservation: %w", expired.Error)
			}
			if expired.RowsAffected != 1 {
				return errors.New("order changed while expiring after late reservation")
			}
			order.Status = model.OrderStatusExpired
			order.ReservedCashPaise = stored.AmountPaise
			order.Version++
		case model.OrderStatusReserved:
			if order.ReservedCashPaise != stored.AmountPaise {
				return errors.New("stored reservation amount does not match Wallet operation")
			}
			if err := activateReservedOrder(tx, &order); err != nil {
				return err
			}
		case model.OrderStatusCancelled, model.OrderStatusExpired, model.OrderStatusRejected:
			// Wallet may have committed before a timeout or process crash. Record a
			// compensating operation in this same transaction.
			result := tx.Model(&model.Order{}).Where("id = ? AND status = ? AND version = ?", order.ID, order.Status, order.Version).
				Updates(map[string]interface{}{
					"reserved_cash_paise": stored.AmountPaise,
					"updated_at":          gorm.Expr("clock_timestamp()"),
					"version":             gorm.Expr("version + 1"),
				})
			if result.Error != nil {
				return fmt.Errorf("record late Wallet reservation on terminal order: %w", result.Error)
			}
			if result.RowsAffected != 1 {
				return errors.New("order changed while recording late Wallet reservation")
			}
			order.ReservedCashPaise = stored.AmountPaise
			order.Version++
		default:
			return fmt.Errorf("unexpected order status after wallet reservation: %s", order.Status)
		}
		if order.Status != model.OrderStatusOpen {
			if err := enqueueReleaseOperation(tx, &order, "late-reservation-compensation"); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *WalletOperationRepository) FailReservation(ctx context.Context, operation *model.WalletOperation, errorCode, rejectCode string) error {
	if operation == nil || operation.ClaimToken == nil || operation.Type != model.WalletOperationReserve {
		return errors.New("a claimed reservation operation is required")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&order, "id = ?", operation.OrderID).Error; err != nil {
			return fmt.Errorf("lock order after Wallet reservation rejection: %w", err)
		}
		var stored model.WalletOperation
		if err := lockClaimedOperation(tx, operation, &stored); err != nil {
			return err
		}
		if err := tx.Model(&model.WalletOperation{}).Where("id = ? AND claim_token = ?", stored.ID, *operation.ClaimToken).
			Updates(map[string]interface{}{
				"status":          model.WalletOperationPermanentFailure,
				"locked_until":    nil,
				"claim_token":     nil,
				"last_error_code": errorCode,
				"updated_at":      gorm.Expr("clock_timestamp()"),
			}).Error; err != nil {
			return fmt.Errorf("mark wallet reservation permanently failed: %w", err)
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
		updates := map[string]interface{}{
			"status":     status,
			"closed_at":  gorm.Expr("clock_timestamp()"),
			"updated_at": gorm.Expr("clock_timestamp()"),
			"version":    gorm.Expr("version + 1"),
		}
		if status == model.OrderStatusRejected {
			updates["reject_code"] = rejectCode
		}
		result := tx.Model(&model.Order{}).Where("id = ? AND status = ? AND version = ?", order.ID, order.Status, order.Version).Updates(updates)
		if result.Error != nil {
			return fmt.Errorf("reject order after Wallet reservation failure: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return errors.New("order changed while applying Wallet reservation failure")
		}
		return nil
	})
}

func (r *WalletOperationRepository) CompleteRelease(ctx context.Context, operation *model.WalletOperation) error {
	if operation == nil || operation.ClaimToken == nil || operation.Type != model.WalletOperationRelease {
		return errors.New("a claimed release operation is required")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&order, "id = ?", operation.OrderID).Error; err != nil {
			return fmt.Errorf("lock order after Wallet release: %w", err)
		}
		var stored model.WalletOperation
		if err := lockClaimedOperation(tx, operation, &stored); err != nil {
			return err
		}
		if order.ReservedCashPaise != stored.AmountPaise {
			return fmt.Errorf("reserved cash mismatch after release: order=%d operation=%d", order.ReservedCashPaise, stored.AmountPaise)
		}
		if err := tx.Model(&model.WalletOperation{}).Where("id = ? AND claim_token = ?", stored.ID, *operation.ClaimToken).
			Updates(map[string]interface{}{
				"status":          model.WalletOperationSucceeded,
				"locked_until":    nil,
				"claim_token":     nil,
				"last_error_code": nil,
				"updated_at":      gorm.Expr("clock_timestamp()"),
			}).Error; err != nil {
			return fmt.Errorf("complete wallet release operation: %w", err)
		}
		result := tx.Model(&model.Order{}).Where("id = ? AND reserved_cash_paise = ?", order.ID, stored.AmountPaise).
			Updates(map[string]interface{}{
				"reserved_cash_paise": 0,
				"updated_at":          gorm.Expr("clock_timestamp()"),
				"version":             gorm.Expr("version + 1"),
			})
		if result.Error != nil {
			return fmt.Errorf("clear released order reservation: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return errors.New("order reservation changed while completing Wallet release")
		}
		return nil
	})
}

func (r *WalletOperationRepository) FailPermanently(ctx context.Context, operation *model.WalletOperation, errorCode string) error {
	if operation == nil || operation.ClaimToken == nil {
		return errors.New("a claimed wallet operation is required")
	}
	result := r.db.WithContext(ctx).Model(&model.WalletOperation{}).
		Where("id = ? AND status = ? AND claim_token = ?", operation.ID, model.WalletOperationProcessing, *operation.ClaimToken).
		Updates(map[string]interface{}{
			"status":          model.WalletOperationPermanentFailure,
			"locked_until":    nil,
			"claim_token":     nil,
			"last_error_code": errorCode,
			"updated_at":      gorm.Expr("clock_timestamp()"),
		})
	if result.Error != nil {
		return fmt.Errorf("mark wallet operation permanently failed: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrWalletOperationClaimLost
	}
	return nil
}

func lockClaimedOperation(tx *gorm.DB, claimed *model.WalletOperation, stored *model.WalletOperation) error {
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND status = ? AND claim_token = ?", claimed.ID, model.WalletOperationProcessing, *claimed.ClaimToken).
		First(stored).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrWalletOperationClaimLost
	}
	if err != nil {
		return fmt.Errorf("lock claimed wallet operation: %w", err)
	}
	return nil
}

package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	model "github.com/hashinnadin/TradeCore/services/portfolio/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PortfolioRepository struct{ db *gorm.DB }

func NewPortfolioRepository(db *gorm.DB) *PortfolioRepository {
	return &PortfolioRepository{db: db}
}

func (r *PortfolioRepository) ReserveShares(ctx context.Context, userID, orderID uuid.UUID, symbol string, quantity int64, idempotencyKey string) (*model.ShareReservation, error) {
	var result ShareReservationRecord
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockAdvisoryKey(tx, "idempotency:"+idempotencyKey); err != nil {
			return err
		}
		if err := lockAdvisoryKey(tx, "order:"+orderID.String()); err != nil {
			return err
		}
		var prior HoldingsLedgerRecord
		err := tx.Where("idempotency_key = ?", idempotencyKey).Take(&prior).Error
		if err == nil {
			if prior.OperationType != "RESERVE" || prior.UserID != userID || prior.OrderID != orderID || prior.Symbol != symbol || prior.Quantity != quantity {
				return model.ErrIdempotencyConflict
			}
			return tx.Where("order_id = ? AND user_id = ?", orderID, userID).Take(&result).Error
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("check reservation idempotency: %w", err)
		}

		var existing ShareReservationRecord
		err = tx.Where("order_id = ?", orderID).Take(&existing).Error
		if err == nil {
			return model.ErrReservationExists
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("check order reservation: %w", err)
		}

		var holding HoldingRecord
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ? AND symbol = ?", userID, symbol).Take(&holding).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return model.ErrHoldingNotFound
			}
			return fmt.Errorf("lock holding for share reservation: %w", err)
		}
		available := holding.TotalQuantity - holding.ReservedQuantity
		if available < quantity {
			return model.ErrInsufficientShares
		}
		if err := tx.Model(&holding).Updates(map[string]any{
			"reserved_quantity": gorm.Expr("reserved_quantity + ?", quantity),
			"version":           gorm.Expr("version + 1"),
			"updated_at":        time.Now().UTC(),
		}).Error; err != nil {
			return fmt.Errorf("update reserved holding quantity: %w", err)
		}

		now := time.Now().UTC()
		result = ShareReservationRecord{
			OrderID: orderID, UserID: userID, Symbol: symbol,
			InitialQuantity: quantity, RemainingQuantity: quantity,
			IdempotencyKey: idempotencyKey, Status: model.ReservationStatusActive,
			CreatedAt: now, UpdatedAt: now,
		}
		if err := tx.Create(&result).Error; err != nil {
			return fmt.Errorf("create share reservation: %w", err)
		}
		ledger := HoldingsLedgerRecord{
			UserID: userID, Symbol: symbol, OrderID: orderID,
			OperationType: "RESERVE", Quantity: quantity,
			ReservedQuantityDelta: quantity, IdempotencyKey: idempotencyKey, CreatedAt: now,
		}
		if err := tx.Create(&ledger).Error; err != nil {
			return fmt.Errorf("append share reservation ledger: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	resultDomain := result.domain()
	return &resultDomain, nil
}

func (r *PortfolioRepository) ReleaseShares(ctx context.Context, userID, orderID uuid.UUID, idempotencyKey string) (*model.ShareReservation, error) {
	var result ShareReservationRecord
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockAdvisoryKey(tx, "idempotency:"+idempotencyKey); err != nil {
			return err
		}
		var prior HoldingsLedgerRecord
		err := tx.Where("idempotency_key = ?", idempotencyKey).Take(&prior).Error
		if err == nil {
			if prior.OperationType != "RELEASE" || prior.UserID != userID || prior.OrderID != orderID {
				return model.ErrIdempotencyConflict
			}
			return tx.Where("order_id = ? AND user_id = ?", orderID, userID).Take(&result).Error
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("check release idempotency: %w", err)
		}

		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("order_id = ? AND user_id = ?", orderID, userID).Take(&result).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return model.ErrReservationNotFound
			}
			return fmt.Errorf("lock share reservation for release: %w", err)
		}
		var holding HoldingRecord
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ? AND symbol = ?", userID, result.Symbol).Take(&holding).Error; err != nil {
			return fmt.Errorf("lock holding for share release: %w", err)
		}
		quantity := result.RemainingQuantity
		now := time.Now().UTC()
		if quantity > 0 {
			if err := tx.Model(&holding).Updates(map[string]any{
				"reserved_quantity": gorm.Expr("reserved_quantity - ?", quantity),
				"version":           gorm.Expr("version + 1"),
				"updated_at":        now,
			}).Error; err != nil {
				return fmt.Errorf("release reserved holding quantity: %w", err)
			}
			result.ReleasedQuantity += quantity
			result.RemainingQuantity = 0
			result.Status = model.ReservationStatusReleased
			result.UpdatedAt = now
			if err := tx.Model(&ShareReservationRecord{}).Where("order_id = ? AND user_id = ?", orderID, userID).Updates(map[string]any{
				"released_quantity":  result.ReleasedQuantity,
				"remaining_quantity": 0,
				"status":             result.Status,
				"updated_at":         now,
			}).Error; err != nil {
				return fmt.Errorf("update released share reservation: %w", err)
			}
		}
		ledger := HoldingsLedgerRecord{
			UserID: userID, Symbol: result.Symbol, OrderID: orderID,
			OperationType: "RELEASE", Quantity: quantity,
			ReservedQuantityDelta: -quantity, IdempotencyKey: idempotencyKey, CreatedAt: now,
		}
		if err := tx.Create(&ledger).Error; err != nil {
			return fmt.Errorf("append share release ledger: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	resultDomain := result.domain()
	return &resultDomain, nil
}

func (r *PortfolioRepository) GetHolding(ctx context.Context, userID uuid.UUID, symbol string) (*model.Holding, error) {
	var holding HoldingRecord
	if err := r.db.WithContext(ctx).Where("user_id = ? AND symbol = ?", userID, symbol).Take(&holding).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, model.ErrHoldingNotFound
		}
		return nil, fmt.Errorf("get holding: %w", err)
	}
	holdingDomain := holding.domain()
	return &holdingDomain, nil
}

func (r *PortfolioRepository) GetHoldings(ctx context.Context, userID uuid.UUID, limit, offset int) ([]model.Holding, error) {
	var records []HoldingRecord
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).
		Order("symbol ASC").Limit(limit).Offset(offset).Find(&records).Error; err != nil {
		return nil, fmt.Errorf("list user holdings: %w", err)
	}
	holdings := make([]model.Holding, 0, len(records))
	for _, record := range records {
		holdings = append(holdings, record.domain())
	}
	return holdings, nil
}

func lockAdvisoryKey(tx *gorm.DB, key string) error {
	if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", key).Error; err != nil {
		return fmt.Errorf("lock Portfolio operation key: %w", err)
	}
	return nil
}

package repository

import (
	"errors"
	"fmt"

	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"gorm.io/gorm"
)

// activateReservedOrder advances an order whose reservation has been persisted
// from RESERVED to OPEN. The row is locked by the caller's transaction. The
// database clock decides the expiry boundary so an expired order cannot be
// reopened by a delayed reservation worker.
func activateReservedOrder(tx *gorm.DB, order *model.Order) error {
	if err := model.ValidateOrderStatusTransition(order.Status, model.OrderStatusOpen); err != nil {
		return err
	}
	result := tx.Model(&model.Order{}).
		Where("id = ? AND status = ? AND version = ? AND (expire_at IS NULL OR expire_at > clock_timestamp())",
			order.ID, model.OrderStatusReserved, order.Version).
		Updates(map[string]interface{}{
			"status":      model.OrderStatusOpen,
			"accepted_at": gorm.Expr("clock_timestamp()"),
			"updated_at":  gorm.Expr("clock_timestamp()"),
			"version":     gorm.Expr("version + 1"),
		})
	if result.Error != nil {
		return fmt.Errorf("activate reserved order: %w", result.Error)
	}
	if result.RowsAffected == 1 {
		order.Status = model.OrderStatusOpen
		order.Version++
		if err := createMatchingCommand(tx, order); err != nil {
			return fmt.Errorf("create matching command during order activation: %w", err)
		}
		return nil
	}

	if err := model.ValidateOrderStatusTransition(order.Status, model.OrderStatusExpired); err != nil {
		return err
	}
	expired := tx.Model(&model.Order{}).
		Where("id = ? AND status = ? AND version = ? AND expire_at IS NOT NULL AND expire_at <= clock_timestamp()",
			order.ID, model.OrderStatusReserved, order.Version).
		Updates(map[string]interface{}{
			"status":     model.OrderStatusExpired,
			"closed_at":  gorm.Expr("clock_timestamp()"),
			"updated_at": gorm.Expr("clock_timestamp()"),
			"version":    gorm.Expr("version + 1"),
		})
	if expired.Error != nil {
		return fmt.Errorf("expire reserved order at activation boundary: %w", expired.Error)
	}
	if expired.RowsAffected != 1 {
		return errors.New("reserved order changed while activation was in progress")
	}
	order.Status = model.OrderStatusExpired
	order.Version++
	return nil
}

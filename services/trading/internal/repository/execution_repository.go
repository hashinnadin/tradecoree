package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/internal/matching/partition"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrCanonicalExecutionConflict = errors.New("canonical execution ID was already used for different details")
var ErrExecutionPartitionOwnershipLost = errors.New("execution partition ownership claim is lost or stale")
var ErrExecutionPartitionMismatch = errors.New("execution partition does not match symbol")

type MatchOrderUpdater func(
	buyOrder *model.Order,
	sellOrder *model.Order,
	buyFills []model.Fill,
	sellFills []model.Fill,
	databaseNow time.Time,
) error

type RecordedMatch struct {
	Event     model.ExecutionEvent
	BuyOrder  model.Order
	SellOrder model.Order
	Created   bool
}

// RecordMatch atomically records the canonical execution, both fill legs,
// both order aggregates, and four durable Wallet/Portfolio settlement intents.
func (r *OrderRepository) RecordMatch(
	ctx context.Context,
	event *model.ExecutionEvent,
	claim model.ExecutionPartitionClaim,
	updateOrders MatchOrderUpdater,
) (*RecordedMatch, error) {
	if event == nil || event.ID == uuid.Nil || event.BuyOrderID == uuid.Nil || event.SellOrderID == uuid.Nil ||
		event.BuyOrderID == event.SellOrderID || event.Symbol == "" || event.Quantity <= 0 ||
		event.PricePaise <= 0 || event.NotionalPaise <= 0 || updateOrders == nil {
		return nil, errors.New("valid canonical execution and order updater are required")
	}
	if claim.PartitionID < 0 || claim.OwnerID == "" || claim.FencingToken <= 0 {
		return nil, ErrExecutionPartitionOwnershipLost
	}
	mapper := r.partitionMapper
	if mapper == nil {
		mapper = partition.NewDefaultMapper()
	}
	expectedPartition, err := mapper.PartitionID(event.Symbol)
	if err != nil || expectedPartition != claim.PartitionID {
		return nil, ErrExecutionPartitionMismatch
	}

	var recorded *RecordedMatch
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Hold the ownership row lock through commit. Lease takeover uses an
		// update of this same row, so it cannot race past this authorization.
		var ownership model.PartitionOwnership
		ownershipErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(`partition_id = ? AND owner_id = ? AND fencing_token = ?
				AND lease_until > clock_timestamp()`, claim.PartitionID, claim.OwnerID, claim.FencingToken).
			First(&ownership).Error
		if errors.Is(ownershipErr, gorm.ErrRecordNotFound) {
			return ErrExecutionPartitionOwnershipLost
		}
		if ownershipErr != nil {
			return fmt.Errorf("lock execution partition ownership: %w", ownershipErr)
		}

		var existing model.ExecutionEvent
		err := tx.First(&existing, "id = ?", event.ID).Error
		if err == nil {
			if !sameCanonicalExecution(&existing, event) {
				return ErrCanonicalExecutionConflict
			}
			var buy, sell model.Order
			if err := tx.First(&buy, "id = ?", event.BuyOrderID).Error; err != nil {
				return fmt.Errorf("load BUY order for duplicate execution: %w", err)
			}
			if err := tx.First(&sell, "id = ?", event.SellOrderID).Error; err != nil {
				return fmt.Errorf("load SELL order for duplicate execution: %w", err)
			}
			recorded = &RecordedMatch{Event: existing, BuyOrder: buy, SellOrder: sell}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("check canonical execution ID: %w", err)
		}

		// Lock both orders in deterministic ID order to avoid opposing matches
		// deadlocking while each attempts to lock the same pair.
		var locked []model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ?", []uuid.UUID{event.BuyOrderID, event.SellOrderID}).
			Order("id ASC").Find(&locked).Error; err != nil {
			return fmt.Errorf("lock orders for execution: %w", err)
		}
		if len(locked) != 2 {
			return gorm.ErrRecordNotFound
		}
		var buyOrder, sellOrder model.Order
		for _, order := range locked {
			switch order.ID {
			case event.BuyOrderID:
				buyOrder = order
			case event.SellOrderID:
				sellOrder = order
			}
		}
		if buyOrder.ID == uuid.Nil || sellOrder.ID == uuid.Nil {
			return gorm.ErrRecordNotFound
		}

		// Recheck after acquiring order locks. Concurrent retries using the same
		// execution ID may have completed while this transaction waited.
		err = tx.First(&existing, "id = ?", event.ID).Error
		if err == nil {
			if !sameCanonicalExecution(&existing, event) {
				return ErrCanonicalExecutionConflict
			}
			recorded = &RecordedMatch{Event: existing, BuyOrder: buyOrder, SellOrder: sellOrder}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("recheck canonical execution ID: %w", err)
		}

		var databaseNow time.Time
		if err := tx.Raw("SELECT clock_timestamp()").Scan(&databaseNow).Error; err != nil {
			return fmt.Errorf("read database time for execution: %w", err)
		}
		var priorFills []model.Fill
		if err := tx.Where("order_id IN ?", []uuid.UUID{buyOrder.ID, sellOrder.ID}).
			Order("executed_at ASC").Order("id ASC").Find(&priorFills).Error; err != nil {
			return fmt.Errorf("load prior execution fills: %w", err)
		}
		buyFills := make([]model.Fill, 0, len(priorFills))
		sellFills := make([]model.Fill, 0, len(priorFills))
		for _, fill := range priorFills {
			if fill.OrderID == buyOrder.ID {
				buyFills = append(buyFills, fill)
			} else if fill.OrderID == sellOrder.ID {
				sellFills = append(sellFills, fill)
			}
		}

		buyVersion, sellVersion := buyOrder.Version, sellOrder.Version
		buyStatus, sellStatus := buyOrder.Status, sellOrder.Status
		if err := updateOrders(&buyOrder, &sellOrder, buyFills, sellFills, databaseNow); err != nil {
			return err
		}
		if buyOrder.Version != buyVersion || sellOrder.Version != sellVersion {
			return errors.New("execution updater must not change order versions")
		}
		if err := model.ValidateOrderStatusTransition(buyStatus, buyOrder.Status); err != nil {
			return err
		}
		if err := model.ValidateOrderStatusTransition(sellStatus, sellOrder.Status); err != nil {
			return err
		}

		event.ExecutedAt = databaseNow.UTC()
		if err := tx.Create(event).Error; err != nil {
			return fmt.Errorf("create canonical execution event: %w", err)
		}
		for _, leg := range []struct {
			order  model.Order
			suffix string
		}{{buyOrder, "BUY"}, {sellOrder, "SELL"}} {
			canonicalID := event.ID
			fill := model.Fill{
				ExecutionID:          event.ID.String() + ":" + leg.suffix,
				CanonicalExecutionID: &canonicalID,
				OrderID:              leg.order.ID,
				Quantity:             event.Quantity,
				PricePaise:           event.PricePaise,
				ExecutedAt:           event.ExecutedAt,
			}
			if err := tx.Create(&fill).Error; err != nil {
				return fmt.Errorf("create %s execution fill: %w", leg.suffix, err)
			}
		}

		if err := persistMatchedOrder(tx, &buyOrder, buyVersion, buyStatus, event.ExecutedAt); err != nil {
			return err
		}
		if err := persistMatchedOrder(tx, &sellOrder, sellVersion, sellStatus, event.ExecutedAt); err != nil {
			return err
		}
		if err := enqueueExecutionSettlement(tx, event, buyOrder, sellOrder); err != nil {
			return err
		}

		buyOrder.Version++
		sellOrder.Version++
		buyOrder.UpdatedAt = event.ExecutedAt
		sellOrder.UpdatedAt = event.ExecutedAt
		if buyOrder.Status == model.OrderStatusFilled {
			buyOrder.ClosedAt = &event.ExecutedAt
		}
		if sellOrder.Status == model.OrderStatusFilled {
			sellOrder.ClosedAt = &event.ExecutedAt
		}
		recorded = &RecordedMatch{Event: *event, BuyOrder: buyOrder, SellOrder: sellOrder, Created: true}
		return nil
	})
	if err != nil {
		if isDuplicateCanonicalExecution(err) {
			return r.resolveDuplicateMatch(ctx, event)
		}
		return nil, fmt.Errorf("record matched execution transaction: %w", err)
	}
	return recorded, nil
}

func persistMatchedOrder(tx *gorm.DB, order *model.Order, version int64, status model.OrderStatus, executedAt time.Time) error {
	updates := map[string]interface{}{
		"filled_quantity":          order.FilledQuantity,
		"average_fill_price_paise": order.AverageFillPricePaise,
		"status":                   order.Status,
		"updated_at":               executedAt,
		"version":                  gorm.Expr("version + 1"),
	}
	if order.Status == model.OrderStatusFilled {
		updates["closed_at"] = executedAt
	}
	result := tx.Model(&model.Order{}).
		Where("id = ? AND version = ? AND status = ?", order.ID, version, status).
		Updates(updates)
	if result.Error != nil {
		return fmt.Errorf("update order %s after execution: %w", order.ID, result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrOrderVersionConflict
	}
	return nil
}

func enqueueExecutionSettlement(tx *gorm.DB, event *model.ExecutionEvent, buy, sell model.Order) error {
	operations := make([]model.ExecutionSettlementOperation, 0, 4)
	for _, leg := range []struct {
		order  model.Order
		target model.SettlementTarget
	}{{buy, model.SettlementTargetWallet}, {buy, model.SettlementTargetPortfolio}, {sell, model.SettlementTargetWallet}, {sell, model.SettlementTargetPortfolio}} {
		operationType := model.SettlementOperationBuy
		if leg.order.Side == model.OrderSideSell {
			operationType = model.SettlementOperationSell
		}
		operations = append(operations, model.ExecutionSettlementOperation{
			ExecutionID: event.ID,
			OrderID:     leg.order.ID, UserID: leg.order.UserID, Target: leg.target,
			Type: operationType, Symbol: event.Symbol, Side: leg.order.Side,
			Quantity: event.Quantity, PricePaise: event.PricePaise, AmountPaise: event.NotionalPaise,
			IdempotencyKey: fmt.Sprintf("execution:%s:%s:%s", event.ID, leg.target, leg.order.ID),
			Status:         model.SettlementOperationPending, AvailableAt: event.ExecutedAt,
		})
	}
	if err := tx.Create(&operations).Error; err != nil {
		return fmt.Errorf("create execution settlement outbox: %w", err)
	}
	return nil
}

func (r *OrderRepository) resolveDuplicateMatch(ctx context.Context, requested *model.ExecutionEvent) (*RecordedMatch, error) {
	var existing model.ExecutionEvent
	if err := r.db.WithContext(ctx).First(&existing, "id = ?", requested.ID).Error; err != nil {
		return nil, fmt.Errorf("resolve duplicate canonical execution: %w", err)
	}
	if !sameCanonicalExecution(&existing, requested) {
		return nil, ErrCanonicalExecutionConflict
	}
	var buy, sell model.Order
	if err := r.db.WithContext(ctx).First(&buy, "id = ?", existing.BuyOrderID).Error; err != nil {
		return nil, fmt.Errorf("load BUY order for duplicate execution: %w", err)
	}
	if err := r.db.WithContext(ctx).First(&sell, "id = ?", existing.SellOrderID).Error; err != nil {
		return nil, fmt.Errorf("load SELL order for duplicate execution: %w", err)
	}
	return &RecordedMatch{Event: existing, BuyOrder: buy, SellOrder: sell}, nil
}

func sameCanonicalExecution(existing, requested *model.ExecutionEvent) bool {
	return existing.ID == requested.ID && existing.Symbol == requested.Symbol &&
		existing.BuyOrderID == requested.BuyOrderID && existing.SellOrderID == requested.SellOrderID &&
		existing.Quantity == requested.Quantity && existing.PricePaise == requested.PricePaise &&
		existing.NotionalPaise == requested.NotionalPaise
}

func isDuplicateCanonicalExecution(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var postgresErr *pgconn.PgError
	return errors.As(err, &postgresErr) && postgresErr.Code == "23505" && postgresErr.ConstraintName == "execution_events_pkey"
}

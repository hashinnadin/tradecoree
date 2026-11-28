package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrDuplicateOrderIdempotencyKey = errors.New("order idempotency key already exists for user")
	ErrDuplicateExecutionID         = errors.New("execution ID already exists with different details")
	ErrOrderVersionConflict         = errors.New("order was updated by another operation")
	ErrOrderExpired                 = errors.New("order expired before status transition")
)

const orderIdempotencyConstraint = "uq_orders_user_idempotency"

const MaxRecoveryBatchSize = 500

var recoveryOrderStatuses = []model.OrderStatus{
	model.OrderStatusPending,
	model.OrderStatusReserved,
	model.OrderStatusOpen,
	model.OrderStatusPartiallyFilled,
}

type OrderRepository struct {
	db *gorm.DB
}

func NewOrderRepository(db *gorm.DB) *OrderRepository {
	return &OrderRepository{db: db}
}

// CreateOrder stores a new order and identifies duplicate user-scoped keys.
func (r *OrderRepository) CreateOrder(ctx context.Context, order *model.Order) error {
	if order == nil {
		return errors.New("order cannot be nil")
	}

	if err := r.db.WithContext(ctx).Create(order).Error; err != nil {
		if isDuplicateOrderIdempotencyError(err) {
			return fmt.Errorf("create order: %w", ErrDuplicateOrderIdempotencyKey)
		}
		return fmt.Errorf("create order: %w", err)
	}

	return nil
}

// GetOrderByID retrieves an order by its ID.
func (r *OrderRepository) GetOrderByID(ctx context.Context, orderID uuid.UUID) (*model.Order, error) {
	if orderID == uuid.Nil {
		return nil, errors.New("order ID is required")
	}

	var order model.Order
	err := r.db.WithContext(ctx).First(&order, "id = ?", orderID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}
		return nil, fmt.Errorf("get order by ID: %w", err)
	}

	return &order, nil
}

// GetOrderByUserID retrieves an order only if it belongs to the given user.
func (r *OrderRepository) GetOrderByUserID(
	ctx context.Context,
	orderID uuid.UUID,
	userID uuid.UUID,
) (*model.Order, error) {
	if orderID == uuid.Nil {
		return nil, errors.New("order ID is required")
	}
	if userID == uuid.Nil {
		return nil, errors.New("user ID is required")
	}

	var order model.Order
	err := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", orderID, userID).
		First(&order).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}
		return nil, fmt.Errorf("get order by user ID: %w", err)
	}

	return &order, nil
}

// GetOrdersByUserID returns a user's orders, newest first.
func (r *OrderRepository) GetOrdersByUserID(
	ctx context.Context,
	userID uuid.UUID,
) ([]model.Order, error) {
	if userID == uuid.Nil {
		return nil, errors.New("user ID is required")
	}

	var orders []model.Order
	err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("created_at DESC").
		Order("id DESC").
		Find(&orders).Error
	if err != nil {
		return nil, fmt.Errorf("get orders by user ID: %w", err)
	}

	return orders, nil
}

type OrderHistoryFilter struct {
	Status    model.OrderStatus
	Symbol    string
	Side      model.OrderSide
	Type      model.OrderType
	StartDate *time.Time
	EndDate   *time.Time
	Limit     int
	Offset    int
}

// GetOrderHistory returns a user's orders matching the supplied filters.
func (r *OrderRepository) GetOrderHistory(
	ctx context.Context,
	userID uuid.UUID,
	filter OrderHistoryFilter,
) ([]model.Order, error) {
	if userID == uuid.Nil {
		return nil, errors.New("user ID is required")
	}

	var orders []model.Order
	query := r.db.WithContext(ctx).Where("user_id = ?", userID)
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.Symbol != "" {
		query = query.Where("symbol = ?", filter.Symbol)
	}
	if filter.Side != "" {
		query = query.Where("side = ?", filter.Side)
	}
	if filter.Type != "" {
		query = query.Where("type = ?", filter.Type)
	}
	if filter.StartDate != nil {
		query = query.Where("created_at >= ?", *filter.StartDate)
	}
	if filter.EndDate != nil {
		query = query.Where("created_at <= ?", *filter.EndDate)
	}

	err := query.
		Order("created_at DESC").
		Order("id DESC").
		Limit(filter.Limit).
		Offset(filter.Offset).
		Find(&orders).Error
	if err != nil {
		return nil, fmt.Errorf("get order history: %w", err)
	}

	return orders, nil
}

type RecoveryCursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
	HasValue  bool
}

type RecoveryOrderRecord struct {
	Order        model.Order
	FillQuantity string
	FillCount    int64
}

type RecoveryOrderPage struct {
	Cutoff time.Time
	Orders []RecoveryOrderRecord
}

// GetOrdersForRecovery returns one read-only, snapshot-consistent page of
// nonterminal orders with aggregate fill quantities. A zero cutoff captures
// the database transaction timestamp for the beginning of the scan.
func (r *OrderRepository) GetOrdersForRecovery(
	ctx context.Context,
	cutoff time.Time,
	cursor RecoveryCursor,
	limit int,
) (RecoveryOrderPage, error) {
	if limit <= 0 || limit > MaxRecoveryBatchSize {
		return RecoveryOrderPage{}, fmt.Errorf("recovery page size must be between 1 and %d", MaxRecoveryBatchSize)
	}

	var page RecoveryOrderPage
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if cutoff.IsZero() {
			if err := tx.Raw("SELECT transaction_timestamp()").Scan(&page.Cutoff).Error; err != nil {
				return fmt.Errorf("capture recovery cutoff: %w", err)
			}
		} else {
			page.Cutoff = cutoff
		}

		query := tx.Model(&model.Order{}).
			Where("status IN ? AND created_at <= ?", recoveryOrderStatuses, page.Cutoff)
		if cursor.HasValue {
			query = query.Where(
				"(created_at > ? OR (created_at = ? AND id > ?))",
				cursor.CreatedAt,
				cursor.CreatedAt,
				cursor.ID,
			)
		}
		var orders []model.Order
		if err := query.Order("created_at ASC").Order("id ASC").Limit(limit).Find(&orders).Error; err != nil {
			return fmt.Errorf("query recovery order page: %w", err)
		}
		page.Orders = make([]RecoveryOrderRecord, len(orders))
		for i := range orders {
			page.Orders[i] = RecoveryOrderRecord{Order: orders[i], FillQuantity: "0"}
		}
		if len(orders) == 0 {
			return nil
		}

		orderIDs := make([]uuid.UUID, len(orders))
		positions := make(map[uuid.UUID]int, len(orders))
		for i := range orders {
			orderIDs[i] = orders[i].ID
			positions[orders[i].ID] = i
		}
		var aggregates []struct {
			OrderID      uuid.UUID
			FillQuantity string
			FillCount    int64
		}
		if err := tx.Model(&model.Fill{}).
			Select("order_id, COALESCE(SUM(quantity), 0)::text AS fill_quantity, COUNT(*) AS fill_count").
			Where("order_id IN ?", orderIDs).
			Group("order_id").
			Scan(&aggregates).Error; err != nil {
			return fmt.Errorf("aggregate recovery fills: %w", err)
		}
		for _, aggregate := range aggregates {
			position, exists := positions[aggregate.OrderID]
			if !exists {
				return fmt.Errorf("fill aggregate returned an order outside the recovery page")
			}
			page.Orders[position].FillQuantity = aggregate.FillQuantity
			page.Orders[position].FillCount = aggregate.FillCount
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return RecoveryOrderPage{}, fmt.Errorf("read recovery page: %w", err)
	}
	return page, nil
}

// GetOrderByIdempotencyKey finds an order using the user's idempotency key.
func (r *OrderRepository) GetOrderByIdempotencyKey(
	ctx context.Context,
	userID uuid.UUID,
	key string,
) (*model.Order, error) {
	if userID == uuid.Nil {
		return nil, errors.New("user ID is required")
	}
	if key == "" {
		return nil, errors.New("idempotency key is required")
	}

	var order model.Order
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND idempotency_key = ?", userID, key).
		First(&order).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}
		return nil, fmt.Errorf("get order by idempotency key: %w", err)
	}

	return &order, nil
}

// UpdateOrder writes the order only if its version still matches the database.
func (r *OrderRepository) UpdateOrder(ctx context.Context, order *model.Order) error {
	if order == nil {
		return errors.New("order cannot be nil")
	}
	if order.ID == uuid.Nil {
		return errors.New("order ID is required")
	}
	if order.Version <= 0 {
		return errors.New("order version must be greater than zero")
	}

	var current model.Order
	if err := r.db.WithContext(ctx).Select("status", "version").First(&current, "id = ?", order.ID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gorm.ErrRecordNotFound
		}
		return fmt.Errorf("load order before update: %w", err)
	}
	if current.Version != order.Version {
		return ErrOrderVersionConflict
	}
	if current.Status != order.Status {
		if err := model.ValidateOrderStatusTransition(current.Status, order.Status); err != nil {
			return err
		}
	}

	updatedAt := time.Now().UTC()
	result := r.db.WithContext(ctx).
		Model(&model.Order{}).
		Where("id = ? AND version = ? AND status = ?", order.ID, order.Version, current.Status).
		Updates(map[string]interface{}{
			"user_id":                  order.UserID,
			"idempotency_key":          order.IdempotencyKey,
			"request_hash":             order.RequestHash,
			"symbol":                   order.Symbol,
			"side":                     order.Side,
			"type":                     order.Type,
			"time_in_force":            order.TimeInForce,
			"expire_at":                order.ExpireAt,
			"status":                   order.Status,
			"quantity":                 order.Quantity,
			"filled_quantity":          order.FilledQuantity,
			"limit_price_paise":        order.LimitPricePaise,
			"average_fill_price_paise": order.AverageFillPricePaise,
			"reserved_cash_paise":      order.ReservedCashPaise,
			"reserved_quantity":        order.ReservedQuantity,
			"reject_code":              order.RejectCode,
			"accepted_at":              order.AcceptedAt,
			"closed_at":                order.ClosedAt,
			"updated_at":               updatedAt,
			"version":                  gorm.Expr("version + 1"),
		})
	if result.Error != nil {
		return fmt.Errorf("update order: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		var existing model.Order
		err := r.db.WithContext(ctx).Select("id").First(&existing, "id = ?", order.ID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gorm.ErrRecordNotFound
		}
		if err != nil {
			return fmt.Errorf("check order version after update: %w", err)
		}
		return ErrOrderVersionConflict
	}

	order.Version++
	order.UpdatedAt = updatedAt
	return nil
}

// GetExpiredOrders returns one bounded batch of orders eligible for expiry.
// RESERVED orders are intentionally excluded until wallet reservations can be
// released safely. DAY and GTD have an expiry timestamp; GTC never does.
func (r *OrderRepository) GetExpiredOrders(
	ctx context.Context,
	_ time.Time,
	limit int,
) ([]model.Order, error) {
	if limit <= 0 {
		return nil, errors.New("expiry batch limit must be positive")
	}
	var orders []model.Order
	err := r.db.WithContext(ctx).
		Where("time_in_force IN ? AND expire_at IS NOT NULL AND expire_at <= clock_timestamp() AND status IN ?",
			[]model.TimeInForce{model.TimeInForceDay, model.TimeInForceGTD},
			[]model.OrderStatus{model.OrderStatusPending, model.OrderStatusOpen, model.OrderStatusPartiallyFilled},
		).
		Order("expire_at ASC").
		Order("id ASC").
		Limit(limit).
		Find(&orders).Error
	if err != nil {
		return nil, fmt.Errorf("find expired orders: %w", err)
	}
	return orders, nil
}

// ExpireOrderIfVersion atomically expires an order only if its ownerless
// lifecycle fields still match the candidate read by the expiry scan.
func (r *OrderRepository) ExpireOrderIfVersion(
	ctx context.Context,
	orderID uuid.UUID,
	expectedVersion int64,
	from model.OrderStatus,
	_ time.Time,
) (bool, error) {
	if err := model.ValidateOrderStatusTransition(from, model.OrderStatusExpired); err != nil {
		return false, err
	}
	result := r.db.WithContext(ctx).
		Model(&model.Order{}).
		Where("id = ? AND version = ? AND status = ? AND time_in_force IN ? AND expire_at IS NOT NULL AND expire_at <= clock_timestamp()",
			orderID,
			expectedVersion,
			from,
			[]model.TimeInForce{model.TimeInForceDay, model.TimeInForceGTD},
		).
		Updates(map[string]interface{}{
			"status":     model.OrderStatusExpired,
			"closed_at":  gorm.Expr("clock_timestamp()"),
			"updated_at": gorm.Expr("clock_timestamp()"),
			"version":    gorm.Expr("version + 1"),
		})
	if result.Error != nil {
		return false, fmt.Errorf("expire order conditionally: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

// CancelOrderIfVersion atomically cancels an eligible order if its owner,
// status, and version still match the values read by the caller. closed_at and
// updated_at are stamped with PostgreSQL's clock_timestamp() so persisted
// timestamps come from the database, not the application server.
func (r *OrderRepository) CancelOrderIfVersion(
	ctx context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	expectedVersion int64,
) (bool, error) {
	eligibleStatuses := model.OrderStatusesThatCanTransitionTo(model.OrderStatusCancelled)
	result := r.db.WithContext(ctx).
		Model(&model.Order{}).
		Where(
			"id = ? AND user_id = ? AND version = ? AND status IN ?",
			orderID,
			userID,
			expectedVersion,
			eligibleStatuses,
		).
		Updates(map[string]interface{}{
			"status":     model.OrderStatusCancelled,
			"closed_at":  gorm.Expr("clock_timestamp()"),
			"updated_at": gorm.Expr("clock_timestamp()"),
			"version":    gorm.Expr("version + 1"),
		})
	if result.Error != nil {
		return false, fmt.Errorf("cancel order conditionally: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

// TransitionOrderIfVersion atomically changes an order status only when its
// owner, source status, and version still match. updated_at, accepted_at, and
// closed_at (for terminal statuses) are stamped with PostgreSQL's
// clock_timestamp() so persisted timestamps come from the database.
func (r *OrderRepository) TransitionOrderIfVersion(
	ctx context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	expectedVersion int64,
	from model.OrderStatus,
	to model.OrderStatus,
) (bool, error) {
	if err := model.ValidateOrderStatusTransition(from, to); err != nil {
		return false, err
	}

	updates := map[string]interface{}{
		"status":     to,
		"updated_at": gorm.Expr("clock_timestamp()"),
		"version":    gorm.Expr("version + 1"),
	}
	if model.IsTerminalOrderStatus(to) {
		updates["closed_at"] = gorm.Expr("clock_timestamp()")
	}
	if to == model.OrderStatusOpen {
		updates["accepted_at"] = gorm.Expr("clock_timestamp()")
	}
	query := r.db.WithContext(ctx).
		Model(&model.Order{}).
		Where(
			"id = ? AND user_id = ? AND version = ? AND status = ?",
			orderID,
			userID,
			expectedVersion,
			from,
		)
	if to == model.OrderStatusOpen {
		query = query.Where("expire_at IS NULL OR expire_at > clock_timestamp()")
	}
	if to == model.OrderStatusReserved {
		query = query.Where("expire_at IS NULL OR expire_at > clock_timestamp()")
	}
	result := query.Updates(updates)
	if result.Error != nil {
		return false, fmt.Errorf("transition order status: %w", result.Error)
	}
	if result.RowsAffected == 0 && (to == model.OrderStatusReserved || to == model.OrderStatusOpen) {
		var expired bool
		if err := r.db.WithContext(ctx).Raw(
			`SELECT EXISTS (
				SELECT 1 FROM orders
				WHERE id = ? AND user_id = ? AND version = ? AND status = ?
				  AND expire_at IS NOT NULL AND expire_at <= clock_timestamp()
			)`,
			orderID, userID, expectedVersion, from,
		).Scan(&expired).Error; err != nil {
			return false, fmt.Errorf("check order expiry after transition conflict: %w", err)
		}
		if expired {
			return false, ErrOrderExpired
		}
	}
	return result.RowsAffected == 1, nil
}

// ModifyOrderIfVersion updates only quantity and limit price while the order
// remains PENDING at the expected version. updated_at is stamped with
// PostgreSQL's clock_timestamp() so the persisted timestamp comes from the
// database.
func (r *OrderRepository) ModifyOrderIfVersion(
	ctx context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	expectedVersion int64,
	quantity int64,
	limitPricePaise *int64,
) (bool, error) {
	result := r.db.WithContext(ctx).
		Model(&model.Order{}).
		Where(
			"id = ? AND user_id = ? AND version = ? AND status = ?",
			orderID,
			userID,
			expectedVersion,
			model.OrderStatusPending,
		).
		Updates(map[string]interface{}{
			"quantity":          quantity,
			"limit_price_paise": limitPricePaise,
			"updated_at":        gorm.Expr("clock_timestamp()"),
			"version":           gorm.Expr("version + 1"),
		})
	if result.Error != nil {
		return false, fmt.Errorf("modify order conditionally: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

type FillOrderUpdater func(order *model.Order, priorFills []model.Fill, databaseNow time.Time) error

// RecordFill locks the order, deduplicates the execution, and commits the fill
// with its order aggregate update in one database transaction.
func (r *OrderRepository) RecordFill(
	ctx context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	fill *model.Fill,
	updateOrder FillOrderUpdater,
) (*model.Order, bool, error) {
	if fill == nil {
		return nil, false, errors.New("fill cannot be nil")
	}
	if updateOrder == nil {
		return nil, false, errors.New("fill order updater is required")
	}
	if fill.OrderID != orderID {
		return nil, false, errors.New("fill order ID does not match target order")
	}

	var resultingOrder *model.Order
	created := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND user_id = ?", orderID, userID).
			First(&order).Error; err != nil {
			return err
		}

		var existing model.Fill
		err := tx.Where("execution_id = ?", fill.ExecutionID).First(&existing).Error
		if err == nil {
			if !sameExecution(&existing, fill) {
				return ErrDuplicateExecutionID
			}
			resultingOrder = &order
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("check duplicate execution: %w", err)
		}

		var priorFills []model.Fill
		if err := tx.Where("order_id = ?", orderID).Find(&priorFills).Error; err != nil {
			return fmt.Errorf("load prior fills: %w", err)
		}
		var databaseNow time.Time
		if err := tx.Raw("SELECT clock_timestamp()").Scan(&databaseNow).Error; err != nil {
			return fmt.Errorf("read database clock before fill: %w", err)
		}
		fill.ExecutedAt = databaseNow.UTC()
		originalStatus := order.Status
		originalVersion := order.Version
		if err := updateOrder(&order, priorFills, databaseNow); err != nil {
			return err
		}
		if err := model.ValidateOrderStatusTransition(originalStatus, order.Status); err != nil {
			return err
		}
		if order.Version != originalVersion {
			return errors.New("fill updater must not change order version")
		}

		if err := tx.Create(fill).Error; err != nil {
			return fmt.Errorf("create fill: %w", err)
		}

		updatedAt := fill.ExecutedAt.UTC()
		updates := map[string]interface{}{
			"filled_quantity":          order.FilledQuantity,
			"average_fill_price_paise": order.AverageFillPricePaise,
			"status":                   order.Status,
			"updated_at":               updatedAt,
			"version":                  gorm.Expr("version + 1"),
		}
		if order.Status == model.OrderStatusFilled {
			updates["closed_at"] = updatedAt
		}
		result := tx.Model(&model.Order{}).
			Where("id = ? AND user_id = ? AND version = ? AND status = ?", orderID, userID, originalVersion, originalStatus).
			Updates(updates)
		if result.Error != nil {
			return fmt.Errorf("update order after fill: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return ErrOrderVersionConflict
		}

		order.Version = originalVersion + 1
		order.UpdatedAt = updatedAt
		if order.Status == model.OrderStatusFilled {
			order.ClosedAt = &updatedAt
		}
		resultingOrder = &order
		created = true
		return nil
	})
	if err != nil {
		if isDuplicateExecutionConstraint(err) {
			return r.resolveDuplicateFill(ctx, userID, fill)
		}
		return nil, false, fmt.Errorf("record fill transaction: %w", err)
	}

	return resultingOrder, created, nil
}

func (r *OrderRepository) resolveDuplicateFill(
	ctx context.Context,
	userID uuid.UUID,
	requested *model.Fill,
) (*model.Order, bool, error) {
	var existing model.Fill
	if err := r.db.WithContext(ctx).Where("execution_id = ?", requested.ExecutionID).First(&existing).Error; err != nil {
		return nil, false, fmt.Errorf("resolve duplicate execution: %w", err)
	}
	if !sameExecution(&existing, requested) {
		return nil, false, ErrDuplicateExecutionID
	}
	var order model.Order
	if err := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", existing.OrderID, userID).
		First(&order).Error; err != nil {
		return nil, false, fmt.Errorf("load order for duplicate execution: %w", err)
	}
	return &order, false, nil
}

func sameExecution(existing, requested *model.Fill) bool {
	return existing.ExecutionID == requested.ExecutionID &&
		existing.OrderID == requested.OrderID &&
		existing.Quantity == requested.Quantity &&
		existing.PricePaise == requested.PricePaise
}

func isDuplicateExecutionConstraint(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}

	var postgresErr *pgconn.PgError
	return errors.As(err, &postgresErr) &&
		postgresErr.Code == "23505" &&
		postgresErr.ConstraintName == "fills_execution_id_key"
}

func isDuplicateOrderIdempotencyError(err error) bool {
	var postgresErr *pgconn.PgError
	return errors.As(err, &postgresErr) &&
		postgresErr.Code == "23505" &&
		postgresErr.ConstraintName == orderIdempotencyConstraint
}

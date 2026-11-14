package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

var (
	ErrDuplicateOrderIdempotencyKey = errors.New("order idempotency key already exists for user")
	ErrOrderVersionConflict         = errors.New("order was updated by another operation")
)

const orderIdempotencyConstraint = "uq_orders_user_idempotency"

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

// CancelOrderIfVersion atomically cancels an eligible order if its owner,
// status, and version still match the values read by the caller.
func (r *OrderRepository) CancelOrderIfVersion(
	ctx context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	expectedVersion int64,
	closedAt time.Time,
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
			"closed_at":  closedAt,
			"updated_at": closedAt,
			"version":    gorm.Expr("version + 1"),
		})
	if result.Error != nil {
		return false, fmt.Errorf("cancel order conditionally: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

// TransitionOrderIfVersion atomically changes an order status only when its
// owner, source status, and version still match.
func (r *OrderRepository) TransitionOrderIfVersion(
	ctx context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	expectedVersion int64,
	from model.OrderStatus,
	to model.OrderStatus,
	updatedAt time.Time,
	closedAt *time.Time,
) (bool, error) {
	if err := model.ValidateOrderStatusTransition(from, to); err != nil {
		return false, err
	}

	updates := map[string]interface{}{
		"status":     to,
		"updated_at": updatedAt,
		"version":    gorm.Expr("version + 1"),
	}
	if closedAt != nil {
		updates["closed_at"] = closedAt
	}
	result := r.db.WithContext(ctx).
		Model(&model.Order{}).
		Where(
			"id = ? AND user_id = ? AND version = ? AND status = ?",
			orderID,
			userID,
			expectedVersion,
			from,
		).
		Updates(updates)
	if result.Error != nil {
		return false, fmt.Errorf("transition order status: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

// ModifyOrderIfVersion updates only quantity and limit price while the order
// remains PENDING at the expected version.
func (r *OrderRepository) ModifyOrderIfVersion(
	ctx context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	expectedVersion int64,
	quantity int64,
	limitPricePaise *int64,
	updatedAt time.Time,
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
			"updated_at":        updatedAt,
			"version":           gorm.Expr("version + 1"),
		})
	if result.Error != nil {
		return false, fmt.Errorf("modify order conditionally: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

func isDuplicateOrderIdempotencyError(err error) bool {
	var postgresErr *pgconn.PgError
	return errors.As(err, &postgresErr) &&
		postgresErr.Code == "23505" &&
		postgresErr.ConstraintName == orderIdempotencyConstraint
}

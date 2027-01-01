package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"time"

	"github.com/google/uuid"
	out "github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

var (
	ErrInvalidOrderInput                = domain.ErrInvalidOrderInput
	ErrInvalidOrderHistory              = domain.ErrInvalidOrderHistory
	ErrIdempotencyConflict              = domain.ErrIdempotencyConflict
	ErrOrderNotFound                    = domain.ErrOrderNotFound
	ErrOrderCancellationNotAllowed      = domain.ErrOrderCancellationNotAllowed
	ErrOrderCancellationConflict        = domain.ErrOrderCancellationConflict
	ErrInvalidOrderModification         = domain.ErrInvalidOrderModification
	ErrOrderModificationNotAllowed      = domain.ErrOrderModificationNotAllowed
	ErrOrderModificationConflict        = domain.ErrOrderModificationConflict
	ErrOrderTransitionConflict          = domain.ErrOrderTransitionConflict
	ErrOrderTransitionRequiresExecution = domain.ErrOrderTransitionRequiresExecution
	ErrInvalidExecution                 = domain.ErrInvalidExecution
	ErrOrderNotExecutable               = domain.ErrOrderNotExecutable
	ErrOrderExpired                     = domain.ErrOrderExpired
	ErrWalletReservationRequired        = domain.ErrWalletReservationRequired
	ErrPortfolioReservationRequired     = domain.ErrPortfolioReservationRequired
	ErrMarketOrderActivationUnsupported = domain.ErrMarketOrderActivationUnsupported
	ErrExecutionIDConflict              = domain.ErrExecutionIDConflict
	ErrExecutionHistoryInconsistent     = domain.ErrExecutionHistoryInconsistent
	ErrInvalidOrderExpiry               = domain.ErrInvalidOrderExpiry
)

const (
	defaultOrderHistoryLimit = 20
	maxOrderHistoryLimit     = 100
)

var (
	validSymbolPattern         = regexp.MustCompile(`^[A-Z0-9][A-Z0-9.&-]{0,19}$`)
	validIdempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,100}$`)
	validExecutionIDPattern    = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,100}$`)
)

type OrderUseCase struct {
	orders out.OrderRepository
}

func NewOrderUseCase(orders out.OrderRepository) *OrderUseCase {
	return &OrderUseCase{orders: orders}
}

type CreateOrderRequest struct {
	UserID          uuid.UUID
	IdempotencyKey  string
	Symbol          string
	Side            domain.OrderSide
	Type            domain.OrderType
	Quantity        int64
	LimitPricePaise *int64
	TimeInForce     domain.TimeInForce
	ExpireAt        *time.Time
}

type GetOrderHistoryRequest struct {
	Status    domain.OrderStatus
	Symbol    string
	Side      domain.OrderSide
	Type      domain.OrderType
	StartDate *time.Time
	EndDate   *time.Time
	Limit     int
	Offset    int
}

type ModifyOrderRequest struct {
	Quantity        *int64
	LimitPricePaise *int64
}

type RecordExecutionRequest struct {
	UserID      uuid.UUID
	OrderID     uuid.UUID
	ExecutionID string
	Quantity    int64
	PricePaise  int64
}

// CreateOrder validates the request, applies user-scoped idempotency, and
// persists a new order in the PENDING state.
func (s *OrderUseCase) CreateOrder(ctx context.Context, request CreateOrderRequest) (*domain.Order, error) {
	if request.TimeInForce == "" {
		request.TimeInForce = domain.TimeInForceGTC
	}
	if err := validateCreateOrderRequest(request); err != nil {
		return nil, err
	}

	requestHash, err := hashCreateOrderRequest(request)
	if err != nil {
		return nil, fmt.Errorf("hash create order request: %w", err)
	}

	existing, err := s.orders.GetOrderByIdempotencyKey(ctx, request.UserID, request.IdempotencyKey)
	if err == nil {
		return resolveIdempotentOrder(existing, requestHash)
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return nil, fmt.Errorf("check order idempotency key: %w", err)
	}

	now := time.Now().UTC()
	expireAt, err := resolveOrderExpiry(request.TimeInForce, request.ExpireAt, now)
	if err != nil {
		return nil, err
	}

	order := &domain.Order{
		ID:                    uuid.New(),
		UserID:                request.UserID,
		IdempotencyKey:        request.IdempotencyKey,
		RequestHash:           requestHash,
		Symbol:                request.Symbol,
		Side:                  request.Side,
		Type:                  request.Type,
		TimeInForce:           request.TimeInForce,
		ExpireAt:              expireAt,
		Status:                domain.OrderStatusPending,
		Quantity:              request.Quantity,
		FilledQuantity:        0,
		LimitPricePaise:       request.LimitPricePaise,
		AverageFillPricePaise: nil,
		ReservedCashPaise:     0,
		ReservedQuantity:      0,
		RejectCode:            nil,
		Version:               1,
	}

	var createErr error
	if request.Side == domain.OrderSideBuy && request.Type == domain.OrderTypeLimit {
		reserveAmount := *request.LimitPricePaise * request.Quantity
		operation := &domain.WalletOperation{
			OrderID:        order.ID,
			UserID:         order.UserID,
			Type:           domain.WalletOperationReserve,
			Status:         domain.WalletOperationPending,
			AmountPaise:    reserveAmount,
			IdempotencyKey: "order:" + order.ID.String() + ":reserve",
			AvailableAt:    now,
		}
		createErr = s.orders.CreateOrderWithWalletOperation(ctx, order, operation)
	} else if request.Side == domain.OrderSideSell && request.Type == domain.OrderTypeLimit {
		operation := &domain.PortfolioOperation{
			OrderID: order.ID, UserID: order.UserID, Type: domain.PortfolioOperationReserve,
			Status: domain.PortfolioOperationPending, Symbol: order.Symbol, Quantity: order.Quantity,
			IdempotencyKey: "order:" + order.ID.String() + ":portfolio-reserve", AvailableAt: now,
		}
		createErr = s.orders.CreateOrderWithPortfolioOperation(ctx, order, operation)
	} else {
		createErr = s.orders.CreateOrder(ctx, order)
	}
	if err := createErr; err != nil {
		if errors.Is(err, domain.ErrDuplicateOrderIdempotencyKey) {
			// A concurrent request may have inserted the same key after the first
			// lookup. Read the winner and apply the same-request/conflict rule.
			existing, lookupErr := s.orders.GetOrderByIdempotencyKey(ctx, request.UserID, request.IdempotencyKey)
			if lookupErr != nil {
				return nil, fmt.Errorf("resolve concurrent order request: %w", lookupErr)
			}
			return resolveIdempotentOrder(existing, requestHash)
		}
		return nil, fmt.Errorf("create order: %w", err)
	}

	return order, nil
}

// ExpireOrders processes one bounded batch. A failed candidate is reported,
// while processing continues for the rest of the batch. A CAS miss is benign:
// another operation already changed or expired that order.
func (s *OrderUseCase) ExpireOrders(ctx context.Context, now time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, fmt.Errorf("%w: batch limit must be positive", ErrInvalidOrderExpiry)
	}
	now = now.UTC()
	orders, err := s.orders.GetExpiredOrders(ctx, now, limit)
	if err != nil {
		return 0, fmt.Errorf("load expired orders: %w", err)
	}

	expired := 0
	var failures []error
	for _, order := range orders {
		if err := domain.ValidateOrderStatusTransition(order.Status, domain.OrderStatusExpired); err != nil {
			failures = append(failures, fmt.Errorf("order %s has non-expirable status %s: %w", order.ID, order.Status, err))
			continue
		}
		updated, err := s.orders.ExpireOrderIfVersion(ctx, order.ID, order.Version, order.Status, now)
		if err != nil {
			failures = append(failures, fmt.Errorf("expire order %s: %w", order.ID, err))
			continue
		}
		if updated {
			expired++
		}
	}
	return expired, errors.Join(failures...)
}

// GetOrder returns an order only when it belongs to the requesting user.
func (s *OrderUseCase) GetOrder(
	ctx context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
) (*domain.Order, error) {
	if userID == uuid.Nil || orderID == uuid.Nil {
		return nil, fmt.Errorf("%w: valid user and order IDs are required", ErrInvalidOrderInput)
	}

	order, err := s.orders.GetOrderByUserID(ctx, orderID, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get order: %w", err)
	}
	return order, nil
}

// GetOrderHistory returns the authenticated user's matching orders, newest first.
func (s *OrderUseCase) GetOrderHistory(
	ctx context.Context,
	userID uuid.UUID,
	filters GetOrderHistoryRequest,
) ([]domain.Order, error) {
	if userID == uuid.Nil {
		return nil, fmt.Errorf("%w: valid user ID is required", ErrInvalidOrderHistory)
	}
	if err := validateOrderHistoryFilters(filters); err != nil {
		return nil, err
	}
	if filters.Limit == 0 {
		filters.Limit = defaultOrderHistoryLimit
	}
	if filters.Limit > maxOrderHistoryLimit {
		filters.Limit = maxOrderHistoryLimit
	}

	orders, err := s.orders.GetOrderHistory(ctx, userID, out.OrderHistoryFilter{
		Status:    filters.Status,
		Symbol:    filters.Symbol,
		Side:      filters.Side,
		Type:      filters.Type,
		StartDate: filters.StartDate,
		EndDate:   filters.EndDate,
		Limit:     filters.Limit,
		Offset:    filters.Offset,
	})
	if err != nil {
		return nil, fmt.Errorf("get order history: %w", err)
	}
	return orders, nil
}

// CancelOrder cancels an order's remaining quantity using version-checked
// persistence so a concurrent fill cannot be overwritten.
func (s *OrderUseCase) CancelOrder(
	ctx context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
) (*domain.Order, error) {
	if userID == uuid.Nil || orderID == uuid.Nil {
		return nil, fmt.Errorf("%w: valid user and order IDs are required", ErrInvalidOrderInput)
	}

	order, err := s.orders.GetOrderByUserID(ctx, orderID, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load order for cancellation: %w", err)
	}
	if order.Status == domain.OrderStatusCancelled {
		return order, nil
	}
	if !isOrderCancellable(order.Status) {
		return nil, ErrOrderCancellationNotAllowed
	}

	updated, err := s.orders.CancelOrderIfVersion(ctx, userID, orderID, order.Version)
	if err != nil {
		return nil, fmt.Errorf("cancel order: %w", err)
	}
	if updated {
		current, err := s.orders.GetOrderByUserID(ctx, orderID, userID)
		if err != nil {
			return nil, fmt.Errorf("reload order after cancellation: %w", err)
		}
		return current, nil
	}

	current, err := s.orders.GetOrderByUserID(ctx, orderID, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reload order after cancellation conflict: %w", err)
	}
	if current.Status == domain.OrderStatusCancelled {
		return current, nil
	}
	if !isOrderCancellable(current.Status) {
		return nil, ErrOrderCancellationNotAllowed
	}
	return nil, ErrOrderCancellationConflict
}

// TransitionOrder applies a non-execution status transition using the order's
// version as a compare-and-set guard. Fill and expiry transitions use dedicated
// operations so their related data changes remain atomic.
func (s *OrderUseCase) TransitionOrder(
	ctx context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	expectedVersion int64,
	to domain.OrderStatus,
) (*domain.Order, error) {
	if userID == uuid.Nil || orderID == uuid.Nil || expectedVersion <= 0 {
		return nil, fmt.Errorf("%w: valid user ID, order ID, and expected version are required", ErrInvalidOrderInput)
	}

	order, err := s.orders.GetOrderByUserID(ctx, orderID, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load order for status transition: %w", err)
	}
	if to == domain.OrderStatusOpen && order.Status == domain.OrderStatusOpen {
		return order, nil
	}
	if order.Version != expectedVersion {
		return nil, ErrOrderTransitionConflict
	}
	if err := domain.ValidateOrderStatusTransition(order.Status, to); err != nil {
		return nil, err
	}
	if to == domain.OrderStatusPartiallyFilled || to == domain.OrderStatusFilled {
		return nil, ErrOrderTransitionRequiresExecution
	}
	if to == domain.OrderStatusReserved && order.Side == domain.OrderSideBuy && order.Type == domain.OrderTypeLimit {
		return nil, ErrWalletReservationRequired
	}
	if to == domain.OrderStatusOpen && order.Type == domain.OrderTypeLimit {
		if order.Side == domain.OrderSideBuy && order.ReservedCashPaise <= 0 {
			return nil, ErrWalletReservationRequired
		}
		if order.Side == domain.OrderSideSell && order.ReservedQuantity < order.Quantity-order.FilledQuantity {
			return nil, ErrPortfolioReservationRequired
		}
	} else if to == domain.OrderStatusOpen {
		return nil, ErrMarketOrderActivationUnsupported
	}
	if to == domain.OrderStatusExpired {
		return nil, ErrInvalidOrderExpiry
	}

	updatedAt := time.Now().UTC()
	if (to == domain.OrderStatusReserved || to == domain.OrderStatusOpen) &&
		order.ExpireAt != nil && !updatedAt.Before(*order.ExpireAt) {
		return nil, ErrOrderExpired
	}
	updated, err := s.orders.TransitionOrderIfVersion(
		ctx,
		userID,
		orderID,
		expectedVersion,
		order.Status,
		to,
	)
	if err != nil {
		if errors.Is(err, domain.ErrOrderExpired) {
			return nil, ErrOrderExpired
		}
		return nil, fmt.Errorf("transition order status: %w", err)
	}
	if !updated {
		if _, err := s.orders.GetOrderByUserID(ctx, orderID, userID); errors.Is(err, domain.ErrNotFound) {
			return nil, ErrOrderNotFound
		} else if err != nil {
			return nil, fmt.Errorf("reload order after transition conflict: %w", err)
		}
		return nil, ErrOrderTransitionConflict
	}

	order, err = s.orders.GetOrderByUserID(ctx, orderID, userID)
	if err != nil {
		return nil, fmt.Errorf("reload order after transition: %w", err)
	}
	return order, nil
}

// ModifyOrder changes a pending order's quantity and/or limit price. Orders
// that may already have wallet reservations or matching activity are excluded
// until those integrations can be updated atomically with the order.
func (s *OrderUseCase) ModifyOrder(
	ctx context.Context,
	userID uuid.UUID,
	orderID uuid.UUID,
	expectedVersion int64,
	request ModifyOrderRequest,
) (*domain.Order, error) {
	if userID == uuid.Nil || orderID == uuid.Nil || expectedVersion <= 0 {
		return nil, fmt.Errorf("%w: valid user ID, order ID, and expected version are required", ErrInvalidOrderModification)
	}
	if request.Quantity == nil && request.LimitPricePaise == nil {
		return nil, fmt.Errorf("%w: at least one field must be changed", ErrInvalidOrderModification)
	}
	if request.Quantity != nil && *request.Quantity <= 0 {
		return nil, fmt.Errorf("%w: quantity must be greater than zero", ErrInvalidOrderModification)
	}
	if request.LimitPricePaise != nil && *request.LimitPricePaise <= 0 {
		return nil, fmt.Errorf("%w: limit price must be greater than zero paise", ErrInvalidOrderModification)
	}

	order, err := s.orders.GetOrderByUserID(ctx, orderID, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load order for modification: %w", err)
	}
	if order.Status != domain.OrderStatusPending {
		return nil, ErrOrderModificationNotAllowed
	}
	if order.Version != expectedVersion {
		return nil, ErrOrderModificationConflict
	}
	if request.LimitPricePaise != nil && order.Type != domain.OrderTypeLimit {
		return nil, fmt.Errorf("%w: only LIMIT orders can change limit price", ErrInvalidOrderModification)
	}

	newQuantity := order.Quantity
	if request.Quantity != nil {
		newQuantity = *request.Quantity
	}
	if newQuantity < order.FilledQuantity {
		return nil, fmt.Errorf("%w: quantity cannot be less than filled quantity", ErrInvalidOrderModification)
	}

	newLimitPricePaise := copyInt64(order.LimitPricePaise)
	if request.LimitPricePaise != nil {
		newLimitPricePaise = copyInt64(request.LimitPricePaise)
	}
	if order.Type == domain.OrderTypeMarket {
		if newLimitPricePaise != nil {
			return nil, fmt.Errorf("%w: MARKET orders cannot have a limit price", ErrInvalidOrderModification)
		}
	} else if newLimitPricePaise == nil || *newLimitPricePaise <= 0 {
		return nil, fmt.Errorf("%w: LIMIT orders require a positive limit price", ErrInvalidOrderModification)
	}

	var reserveAmountPaise *int64
	if order.Side == domain.OrderSideBuy && order.Type == domain.OrderTypeLimit {
		price := *newLimitPricePaise
		if newQuantity > int64(^uint64(0)>>1)/price {
			return nil, fmt.Errorf("%w: order amount exceeds maximum supported value", ErrInvalidOrderModification)
		}
		amount := newQuantity * price
		reserveAmountPaise = &amount
	}
	updated, err := s.orders.ModifyOrderIfVersion(
		ctx,
		userID,
		orderID,
		expectedVersion,
		newQuantity,
		newLimitPricePaise,
		reserveAmountPaise,
	)
	if err != nil {
		return nil, fmt.Errorf("modify order: %w", err)
	}
	if updated {
		current, err := s.orders.GetOrderByUserID(ctx, orderID, userID)
		if err != nil {
			return nil, fmt.Errorf("reload order after modification: %w", err)
		}
		return current, nil
	}

	current, err := s.orders.GetOrderByUserID(ctx, orderID, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reload order after modification conflict: %w", err)
	}
	if current.Status != domain.OrderStatusPending {
		return nil, ErrOrderModificationNotAllowed
	}
	return nil, ErrOrderModificationConflict
}

// RecordExecution persists one fill and updates its order atomically.
func (s *OrderUseCase) RecordExecution(
	ctx context.Context,
	request RecordExecutionRequest,
) (*domain.Order, error) {
	if request.UserID == uuid.Nil || request.OrderID == uuid.Nil {
		return nil, fmt.Errorf("%w: valid user and order IDs are required", ErrInvalidExecution)
	}
	if !validExecutionIDPattern.MatchString(request.ExecutionID) {
		return nil, fmt.Errorf("%w: execution ID must be 1-100 letters, digits, or ._:- characters", ErrInvalidExecution)
	}
	if request.Quantity <= 0 {
		return nil, fmt.Errorf("%w: execution quantity must be greater than zero", ErrInvalidExecution)
	}
	if request.PricePaise <= 0 {
		return nil, fmt.Errorf("%w: execution price must be greater than zero paise", ErrInvalidExecution)
	}

	fill := &domain.Fill{
		ExecutionID: request.ExecutionID,
		OrderID:     request.OrderID,
		Quantity:    request.Quantity,
		PricePaise:  request.PricePaise,
	}
	order, _, err := s.orders.RecordFill(ctx, request.UserID, request.OrderID, fill,
		func(order *domain.Order, priorFills []domain.Fill, databaseNow time.Time) error {
			if order.Status != domain.OrderStatusOpen && order.Status != domain.OrderStatusPartiallyFilled {
				return ErrOrderNotExecutable
			}
			if order.ExpireAt != nil && !databaseNow.Before(*order.ExpireAt) {
				return ErrOrderExpired
			}
			if order.Side != domain.OrderSideBuy && order.Side != domain.OrderSideSell {
				return fmt.Errorf("%w: order side is invalid", ErrInvalidExecution)
			}
			if order.Type == domain.OrderTypeLimit {
				if order.LimitPricePaise == nil || *order.LimitPricePaise <= 0 {
					return fmt.Errorf("%w: LIMIT order has no valid limit price", ErrInvalidExecution)
				}
				if (order.Side == domain.OrderSideBuy && request.PricePaise > *order.LimitPricePaise) ||
					(order.Side == domain.OrderSideSell && request.PricePaise < *order.LimitPricePaise) {
					return fmt.Errorf("%w: execution price violates the order limit", ErrInvalidExecution)
				}
			} else if order.Type != domain.OrderTypeMarket {
				return fmt.Errorf("%w: order type is invalid", ErrInvalidExecution)
			}

			filledQuantity, averagePrice, err := calculateWeightedAverageFillPrice(
				order.ID,
				order.FilledQuantity,
				order.AverageFillPricePaise,
				priorFills,
				request.Quantity,
				request.PricePaise,
				order.Quantity,
			)
			if err != nil {
				return err
			}
			order.FilledQuantity = filledQuantity
			order.AverageFillPricePaise = &averagePrice
			if filledQuantity == order.Quantity {
				order.Status = domain.OrderStatusFilled
			} else {
				order.Status = domain.OrderStatusPartiallyFilled
			}
			return nil
		},
	)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, ErrOrderNotFound
	}
	if errors.Is(err, domain.ErrDuplicateExecutionID) {
		return nil, ErrExecutionIDConflict
	}
	if err != nil {
		return nil, fmt.Errorf("record execution: %w", err)
	}
	return order, nil
}

func calculateWeightedAverageFillPrice(
	orderID uuid.UUID,
	filledQuantity int64,
	storedAverage *int64,
	priorFills []domain.Fill,
	executionQuantity int64,
	executionPricePaise int64,
	orderQuantity int64,
) (int64, int64, error) {
	if filledQuantity < 0 || orderQuantity <= 0 || filledQuantity > orderQuantity {
		return 0, 0, ErrExecutionHistoryInconsistent
	}

	totalQuantity := new(big.Int)
	totalNotional := new(big.Int)
	for _, fill := range priorFills {
		if fill.OrderID != orderID || fill.Quantity <= 0 || fill.PricePaise <= 0 {
			return 0, 0, ErrExecutionHistoryInconsistent
		}
		quantity := big.NewInt(fill.Quantity)
		price := big.NewInt(fill.PricePaise)
		totalQuantity.Add(totalQuantity, quantity)
		totalNotional.Add(totalNotional, new(big.Int).Mul(quantity, price))
	}
	if !totalQuantity.IsInt64() || totalQuantity.Int64() != filledQuantity {
		return 0, 0, ErrExecutionHistoryInconsistent
	}
	if filledQuantity == 0 {
		if storedAverage != nil || len(priorFills) != 0 {
			return 0, 0, ErrExecutionHistoryInconsistent
		}
	} else if storedAverage == nil || *storedAverage <= 0 {
		return 0, 0, ErrExecutionHistoryInconsistent
	} else {
		priorAverage, ok := roundedWeightedAverage(totalNotional, totalQuantity)
		if !ok || priorAverage != *storedAverage {
			return 0, 0, ErrExecutionHistoryInconsistent
		}
	}

	remaining := orderQuantity - filledQuantity
	if executionQuantity > remaining {
		return 0, 0, fmt.Errorf("%w: execution exceeds remaining order quantity", ErrInvalidExecution)
	}
	newFilledQuantity := filledQuantity + executionQuantity
	newTotalQuantity := new(big.Int).Add(totalQuantity, big.NewInt(executionQuantity))
	if !newTotalQuantity.IsInt64() || newTotalQuantity.Int64() != newFilledQuantity {
		return 0, 0, ErrExecutionHistoryInconsistent
	}
	totalNotional.Add(totalNotional, new(big.Int).Mul(big.NewInt(executionQuantity), big.NewInt(executionPricePaise)))

	// Round the exact weighted average to the nearest paise, with half values
	// rounded upward. Prior Fill rows are used so earlier rounding is not reused.
	average, ok := roundedWeightedAverage(totalNotional, newTotalQuantity)
	if !ok {
		return 0, 0, ErrExecutionHistoryInconsistent
	}
	return newFilledQuantity, average, nil
}

func roundedWeightedAverage(totalNotional, totalQuantity *big.Int) (int64, bool) {
	if totalQuantity.Sign() <= 0 {
		return 0, false
	}
	numerator := new(big.Int).Add(
		new(big.Int).Set(totalNotional),
		new(big.Int).Rsh(new(big.Int).Set(totalQuantity), 1),
	)
	average := new(big.Int).Quo(numerator, totalQuantity)
	if !average.IsInt64() || average.Sign() <= 0 {
		return 0, false
	}
	return average.Int64(), true
}

func copyInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func isOrderCancellable(status domain.OrderStatus) bool {
	return domain.ValidateOrderStatusTransition(status, domain.OrderStatusCancelled) == nil
}

func validateOrderHistoryFilters(filters GetOrderHistoryRequest) error {
	if filters.Status != "" {
		switch filters.Status {
		case domain.OrderStatusPending, domain.OrderStatusReserved, domain.OrderStatusOpen,
			domain.OrderStatusPartiallyFilled, domain.OrderStatusFilled,
			domain.OrderStatusCancelled, domain.OrderStatusRejected, domain.OrderStatusExpired:
		default:
			return fmt.Errorf("%w: unsupported status", ErrInvalidOrderHistory)
		}
	}
	if filters.Symbol != "" && !validSymbolPattern.MatchString(filters.Symbol) {
		return fmt.Errorf("%w: invalid symbol", ErrInvalidOrderHistory)
	}
	if filters.Side != "" && filters.Side != domain.OrderSideBuy && filters.Side != domain.OrderSideSell {
		return fmt.Errorf("%w: side must be BUY or SELL", ErrInvalidOrderHistory)
	}
	if filters.Type != "" && filters.Type != domain.OrderTypeMarket && filters.Type != domain.OrderTypeLimit {
		return fmt.Errorf("%w: type must be MARKET or LIMIT", ErrInvalidOrderHistory)
	}
	if filters.StartDate != nil && filters.EndDate != nil && filters.EndDate.Before(*filters.StartDate) {
		return fmt.Errorf("%w: end date must not be before start date", ErrInvalidOrderHistory)
	}
	if filters.Limit < 0 {
		return fmt.Errorf("%w: limit must not be negative", ErrInvalidOrderHistory)
	}
	if filters.Offset < 0 {
		return fmt.Errorf("%w: offset must not be negative", ErrInvalidOrderHistory)
	}
	return nil
}

func validateCreateOrderRequest(request CreateOrderRequest) error {
	if request.UserID == uuid.Nil {
		return fmt.Errorf("%w: valid user ID is required", ErrInvalidOrderInput)
	}
	if !validSymbolPattern.MatchString(request.Symbol) {
		return fmt.Errorf("%w: symbol must be 1-20 uppercase letters, digits, or .&- characters", ErrInvalidOrderInput)
	}
	if request.Quantity <= 0 {
		return fmt.Errorf("%w: quantity must be greater than zero", ErrInvalidOrderInput)
	}
	if request.Type == domain.OrderTypeLimit &&
		request.LimitPricePaise != nil &&
		*request.LimitPricePaise > 0 {

		price := *request.LimitPricePaise
		const maxInt64 = int64(1<<63 - 1)

		if request.Quantity > maxInt64/price {
			return fmt.Errorf("%w: order amount exceeds maximum supported value", ErrInvalidOrderInput)
		}
	}
	switch request.Side {
	case domain.OrderSideBuy, domain.OrderSideSell:
	default:
		return fmt.Errorf("%w: side must be BUY or SELL", ErrInvalidOrderInput)
	}
	switch request.Type {
	case domain.OrderTypeMarket:
		if request.LimitPricePaise != nil {
			return fmt.Errorf("%w: MARKET order cannot have a limit price", ErrInvalidOrderInput)
		}
	case domain.OrderTypeLimit:
		if request.LimitPricePaise == nil || *request.LimitPricePaise <= 0 {
			return fmt.Errorf("%w: LIMIT order requires a positive limit price in paise", ErrInvalidOrderInput)
		}
	default:
		return fmt.Errorf("%w: type must be MARKET or LIMIT", ErrInvalidOrderInput)
	}
	if request.Quantity <= 0 {
		return fmt.Errorf("%w: quantity must be greater than zero", ErrInvalidOrderInput)
	}
	if !validIdempotencyKeyPattern.MatchString(request.IdempotencyKey) {
		return fmt.Errorf("%w: idempotency key must be 1-100 letters, digits, or ._:- characters", ErrInvalidOrderInput)
	}
	switch request.TimeInForce {
	case domain.TimeInForceGTC:
		if request.ExpireAt != nil {
			return fmt.Errorf("%w: GTC orders cannot specify an expiry", ErrInvalidOrderInput)
		}
	case domain.TimeInForceDay:
		if request.ExpireAt != nil {
			return fmt.Errorf("%w: DAY expiry is calculated by the service", ErrInvalidOrderInput)
		}
	case domain.TimeInForceGTD:
		if request.ExpireAt == nil {
			return fmt.Errorf("%w: GTD orders require an expiry timestamp", ErrInvalidOrderInput)
		}
	default:
		return fmt.Errorf("%w: time in force must be DAY, GTC, or GTD", ErrInvalidOrderInput)
	}
	return nil
}

func hashCreateOrderRequest(request CreateOrderRequest) (string, error) {
	timeInForce := request.TimeInForce
	if timeInForce == "" {
		timeInForce = domain.TimeInForceGTC
	}
	canonical := struct {
		UserID          string             `json:"user_id"`
		Symbol          string             `json:"symbol"`
		Side            domain.OrderSide   `json:"side"`
		Type            domain.OrderType   `json:"type"`
		TimeInForce     domain.TimeInForce `json:"time_in_force"`
		ExpireAt        *time.Time         `json:"expire_at,omitempty"`
		Quantity        int64              `json:"quantity"`
		LimitPricePaise *int64             `json:"limit_price_paise"`
	}{
		UserID:          request.UserID.String(),
		Symbol:          request.Symbol,
		Side:            request.Side,
		Type:            request.Type,
		TimeInForce:     timeInForce,
		Quantity:        request.Quantity,
		LimitPricePaise: request.LimitPricePaise,
	}
	if timeInForce == domain.TimeInForceGTD && request.ExpireAt != nil {
		expiry := request.ExpireAt.UTC()
		canonical.ExpireAt = &expiry
	}

	payload, err := json.Marshal(canonical)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:]), nil
}

var indiaLocation = func() *time.Location {
	location, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		// Asia/Kolkata has no daylight-saving changes; this fixed offset keeps
		// expiry calculations deterministic if system zoneinfo is unavailable.
		return time.FixedZone("IST", 5*60*60+30*60)
	}
	return location
}()

// resolveOrderExpiry applies the platform's current paper-trading calendar:
// a DAY order expires at 15:30 IST on the next weekday session; GTD uses the
// caller timestamp and GTC has no automatic expiry. Exchange holidays are not
// modeled yet and must be added before treating this as exchange-calendar time.
func resolveOrderExpiry(tif domain.TimeInForce, requested *time.Time, now time.Time) (*time.Time, error) {
	switch tif {
	case domain.TimeInForceGTC:
		return nil, nil
	case domain.TimeInForceGTD:
		if requested == nil || !requested.After(now) {
			return nil, fmt.Errorf("%w: GTD expiry must be in the future", ErrInvalidOrderInput)
		}
		expiry := requested.UTC()
		return &expiry, nil
	case domain.TimeInForceDay:
		localNow := now.In(indiaLocation)
		date := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 15, 30, 0, 0, indiaLocation)
		if !localNow.Before(date) {
			date = date.AddDate(0, 0, 1)
		}
		for date.Weekday() == time.Saturday || date.Weekday() == time.Sunday {
			date = date.AddDate(0, 0, 1)
		}
		expiry := date.UTC()
		return &expiry, nil
	default:
		return nil, fmt.Errorf("%w: unsupported time in force", ErrInvalidOrderInput)
	}
}

func resolveIdempotentOrder(existing *domain.Order, requestHash string) (*domain.Order, error) {
	if existing.RequestHash != requestHash {
		return nil, ErrIdempotencyConflict
	}
	return existing, nil
}

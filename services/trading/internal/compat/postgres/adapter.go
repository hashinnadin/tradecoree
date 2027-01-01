package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
	"gorm.io/gorm"
)

// OrderRepository adapts the current GORM repository to the application-owned
// port. Each delegated write remains the same transaction-owning repository
// operation; the adapter only translates values and error identities.
type LegacyOrderStore interface {
	CreateOrder(context.Context, *model.Order) error
	CreateOrderWithWalletOperation(context.Context, *model.Order, *model.WalletOperation) error
	CreateOrderWithPortfolioOperation(context.Context, *model.Order, *model.PortfolioOperation) error
	GetOrderByUserID(context.Context, uuid.UUID, uuid.UUID) (*model.Order, error)
	GetOrderByIdempotencyKey(context.Context, uuid.UUID, string) (*model.Order, error)
	GetOrderHistory(context.Context, uuid.UUID, repository.OrderHistoryFilter) ([]model.Order, error)
	CancelOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64) (bool, error)
	ModifyOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64, int64, *int64, *int64) (bool, error)
	TransitionOrderIfVersion(context.Context, uuid.UUID, uuid.UUID, int64, model.OrderStatus, model.OrderStatus) (bool, error)
	RecordFill(context.Context, uuid.UUID, uuid.UUID, *model.Fill, repository.FillOrderUpdater) (*model.Order, bool, error)
	GetExpiredOrders(context.Context, time.Time, int) ([]model.Order, error)
	ExpireOrderIfVersion(context.Context, uuid.UUID, int64, model.OrderStatus, time.Time) (bool, error)
}

type OrderRepository struct{ repo LegacyOrderStore }

func NewOrderRepository(repo *repository.OrderRepository) *OrderRepository {
	return &OrderRepository{repo: repo}
}

func NewOrderStoreAdapter(repo LegacyOrderStore) *OrderRepository {
	return &OrderRepository{repo: repo}
}

type LegacyRecoveryStore interface {
	GetOrdersForRecovery(context.Context, time.Time, repository.RecoveryCursor, int) (repository.RecoveryOrderPage, error)
}

type RecoveryStore struct{ store LegacyRecoveryStore }

func NewRecoveryStoreAdapter(store LegacyRecoveryStore) *RecoveryStore {
	return &RecoveryStore{store: store}
}

func (a *RecoveryStore) GetOrdersForRecovery(ctx context.Context, cutoff time.Time, cursor out.RecoveryCursor, limit int) (out.RecoveryOrderPage, error) {
	page, err := a.store.GetOrdersForRecovery(ctx, cutoff, repository.RecoveryCursor{CreatedAt: cursor.CreatedAt, ID: cursor.ID, HasValue: cursor.HasValue}, limit)
	if err != nil {
		return out.RecoveryOrderPage{}, mapRepositoryError(err)
	}
	result := out.RecoveryOrderPage{Cutoff: page.Cutoff, Orders: make([]out.RecoveryOrderRecord, len(page.Orders))}
	for i, row := range page.Orders {
		result.Orders[i] = out.RecoveryOrderRecord{Order: fromOrderRecord(row.Order), FillQuantity: row.FillQuantity, FillCount: row.FillCount}
	}
	return result, nil
}

func (a *OrderRepository) CreateOrder(ctx context.Context, order *domain.Order) error {
	record := toOrderRecord(order)
	err := a.repo.CreateOrder(ctx, &record)
	*order = fromOrderRecord(record)
	return mapRepositoryError(err)
}

func (a *OrderRepository) CreateOrderWithWalletOperation(ctx context.Context, order *domain.Order, operation *domain.WalletOperation) error {
	orderRecord, operationRecord := toOrderRecord(order), toWalletOperationRecord(operation)
	err := a.repo.CreateOrderWithWalletOperation(ctx, &orderRecord, &operationRecord)
	*order = fromOrderRecord(orderRecord)
	*operation = fromWalletOperationRecord(operationRecord)
	return mapRepositoryError(err)
}

func (a *OrderRepository) CreateOrderWithPortfolioOperation(ctx context.Context, order *domain.Order, operation *domain.PortfolioOperation) error {
	orderRecord, operationRecord := toOrderRecord(order), toPortfolioOperationRecord(operation)
	err := a.repo.CreateOrderWithPortfolioOperation(ctx, &orderRecord, &operationRecord)
	*order = fromOrderRecord(orderRecord)
	*operation = fromPortfolioOperationRecord(operationRecord)
	return mapRepositoryError(err)
}

func (a *OrderRepository) GetOrderByUserID(ctx context.Context, orderID, userID uuid.UUID) (*domain.Order, error) {
	order, err := a.repo.GetOrderByUserID(ctx, orderID, userID)
	if err != nil {
		return nil, mapRepositoryError(err)
	}
	result := fromOrderRecord(*order)
	return &result, nil
}

func (a *OrderRepository) GetOrderByIdempotencyKey(ctx context.Context, userID uuid.UUID, key string) (*domain.Order, error) {
	order, err := a.repo.GetOrderByIdempotencyKey(ctx, userID, key)
	if err != nil {
		return nil, mapRepositoryError(err)
	}
	result := fromOrderRecord(*order)
	return &result, nil
}

func (a *OrderRepository) GetOrderHistory(ctx context.Context, userID uuid.UUID, filter out.OrderHistoryFilter) ([]domain.Order, error) {
	records, err := a.repo.GetOrderHistory(ctx, userID, repository.OrderHistoryFilter{
		Status: model.OrderStatus(filter.Status), Symbol: filter.Symbol, Side: model.OrderSide(filter.Side),
		Type: model.OrderType(filter.Type), StartDate: filter.StartDate, EndDate: filter.EndDate,
		Limit: filter.Limit, Offset: filter.Offset,
	})
	if err != nil {
		return nil, mapRepositoryError(err)
	}
	orders := make([]domain.Order, len(records))
	for i := range records {
		orders[i] = fromOrderRecord(records[i])
	}
	return orders, nil
}

func (a *OrderRepository) CancelOrderIfVersion(ctx context.Context, userID, orderID uuid.UUID, version int64) (bool, error) {
	updated, err := a.repo.CancelOrderIfVersion(ctx, userID, orderID, version)
	return updated, mapRepositoryError(err)
}

func (a *OrderRepository) ModifyOrderIfVersion(ctx context.Context, userID, orderID uuid.UUID, version, quantity int64, price, reserve *int64) (bool, error) {
	updated, err := a.repo.ModifyOrderIfVersion(ctx, userID, orderID, version, quantity, price, reserve)
	return updated, mapRepositoryError(err)
}

func (a *OrderRepository) TransitionOrderIfVersion(ctx context.Context, userID, orderID uuid.UUID, version int64, from, to domain.OrderStatus) (bool, error) {
	updated, err := a.repo.TransitionOrderIfVersion(ctx, userID, orderID, version, model.OrderStatus(from), model.OrderStatus(to))
	return updated, mapRepositoryError(err)
}

func (a *OrderRepository) RecordFill(ctx context.Context, userID, orderID uuid.UUID, fill *domain.Fill, update out.FillOrderUpdater) (*domain.Order, bool, error) {
	record := toFillRecord(fill)
	order, created, err := a.repo.RecordFill(ctx, userID, orderID, &record, func(order *model.Order, fills []model.Fill, now time.Time) error {
		domainOrder := fromOrderRecord(*order)
		domainFills := make([]domain.Fill, len(fills))
		for i := range fills {
			domainFills[i] = fromFillRecord(fills[i])
		}
		if err := update(&domainOrder, domainFills, now); err != nil {
			return err
		}
		*order = toOrderRecord(&domainOrder)
		return nil
	})
	*fill = fromFillRecord(record)
	if err != nil {
		return nil, created, mapRepositoryError(err)
	}
	result := fromOrderRecord(*order)
	return &result, created, nil
}

func (a *OrderRepository) GetExpiredOrders(ctx context.Context, now time.Time, limit int) ([]domain.Order, error) {
	records, err := a.repo.GetExpiredOrders(ctx, now, limit)
	if err != nil {
		return nil, mapRepositoryError(err)
	}
	orders := make([]domain.Order, len(records))
	for i := range records {
		orders[i] = fromOrderRecord(records[i])
	}
	return orders, nil
}

func (a *OrderRepository) ExpireOrderIfVersion(ctx context.Context, id uuid.UUID, version int64, from domain.OrderStatus, now time.Time) (bool, error) {
	updated, err := a.repo.ExpireOrderIfVersion(ctx, id, version, model.OrderStatus(from), now)
	return updated, mapRepositoryError(err)
}

type LegacyExecutionStore interface {
	RecordMatch(context.Context, *model.ExecutionEvent, model.ExecutionPartitionClaim, repository.MatchOrderUpdater) (*repository.RecordedMatch, error)
}

type ExecutionRepository struct{ repo LegacyExecutionStore }

func NewExecutionRepository(repo *repository.OrderRepository) *ExecutionRepository {
	return &ExecutionRepository{repo: repo}
}

func NewExecutionStoreAdapter(repo LegacyExecutionStore) *ExecutionRepository {
	return &ExecutionRepository{repo: repo}
}

func (a *ExecutionRepository) RecordMatch(ctx context.Context, event *domain.ExecutionEvent, claim domain.ExecutionPartitionClaim, update out.MatchOrderUpdater) (*domain.RecordedMatch, error) {
	record, err := a.repo.RecordMatch(ctx, toExecutionRecord(event), model.ExecutionPartitionClaim(claim), func(buy, sell *model.Order, buyFills, sellFills []model.Fill, now time.Time) error {
		dBuy, dSell := fromOrderRecord(*buy), fromOrderRecord(*sell)
		dBuyFills, dSellFills := make([]domain.Fill, len(buyFills)), make([]domain.Fill, len(sellFills))
		for i := range buyFills {
			dBuyFills[i] = fromFillRecord(buyFills[i])
		}
		for i := range sellFills {
			dSellFills[i] = fromFillRecord(sellFills[i])
		}
		if err := update(&dBuy, &dSell, dBuyFills, dSellFills, now); err != nil {
			return err
		}
		*buy, *sell = toOrderRecord(&dBuy), toOrderRecord(&dSell)
		return nil
	})
	if err != nil {
		return nil, mapRepositoryError(err)
	}
	return &domain.RecordedMatch{Event: fromExecutionRecord(record.Event), BuyOrder: fromOrderRecord(record.BuyOrder), SellOrder: fromOrderRecord(record.SellOrder), Created: record.Created}, nil
}

type MatchingCommandRepository struct {
	repo *repository.MatchingCommandRepository
}

func NewMatchingCommandRepository(repo *repository.MatchingCommandRepository) *MatchingCommandRepository {
	return &MatchingCommandRepository{repo: repo}
}
func (a *MatchingCommandRepository) ClaimNext(ctx context.Context, partitionID int, owner string, token int64, lease time.Duration) (*domain.MatchingCommand, error) {
	command, err := a.repo.ClaimNext(ctx, partitionID, owner, token, lease)
	if err != nil {
		return nil, mapRepositoryError(err)
	}
	if command == nil {
		return nil, nil
	}
	result := fromMatchingCommandRecord(*command)
	return &result, nil
}
func (a *MatchingCommandRepository) Complete(ctx context.Context, command *domain.MatchingCommand) error {
	record := toMatchingCommandRecord(command)
	return mapRepositoryError(a.repo.Complete(ctx, &record))
}
func (a *MatchingCommandRepository) Retry(ctx context.Context, command *domain.MatchingCommand, code string, delay time.Duration) error {
	record := toMatchingCommandRecord(command)
	return mapRepositoryError(a.repo.Retry(ctx, &record, code, delay))
}
func (a *MatchingCommandRepository) Fail(ctx context.Context, command *domain.MatchingCommand, code string) error {
	record := toMatchingCommandRecord(command)
	return mapRepositoryError(a.repo.Fail(ctx, &record, code))
}

type PartitionOwnershipRepository struct {
	repo *repository.PartitionOwnershipRepository
}

func NewPartitionOwnershipRepository(repo *repository.PartitionOwnershipRepository) *PartitionOwnershipRepository {
	return &PartitionOwnershipRepository{repo: repo}
}
func (a *PartitionOwnershipRepository) AcquirePartition(ctx context.Context, partitionID int, owner string, lease time.Duration) (*domain.PartitionOwnership, error) {
	value, err := a.repo.AcquirePartition(ctx, partitionID, owner, lease)
	if err != nil {
		return nil, mapRepositoryError(err)
	}
	return &domain.PartitionOwnership{PartitionID: value.PartitionID, OwnerID: clonePointer(value.OwnerID), LeaseUntil: value.LeaseUntil, FencingToken: value.FencingToken, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt}, nil
}
func (a *PartitionOwnershipRepository) RenewPartitionLease(ctx context.Context, id int, owner string, token int64, lease time.Duration) error {
	return mapRepositoryError(a.repo.RenewPartitionLease(ctx, id, owner, token, lease))
}
func (a *PartitionOwnershipRepository) ReleasePartition(ctx context.Context, id int, owner string, token int64) error {
	return mapRepositoryError(a.repo.ReleasePartition(ctx, id, owner, token))
}

func mapRepositoryError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return domain.ErrNotFound
	case errors.Is(err, repository.ErrDuplicateOrderIdempotencyKey):
		return domain.ErrDuplicateOrderIdempotencyKey
	case errors.Is(err, repository.ErrDuplicateExecutionID):
		return domain.ErrDuplicateExecutionID
	case errors.Is(err, repository.ErrOrderExpired):
		return domain.ErrOrderExpired
	case errors.Is(err, repository.ErrOrderVersionConflict):
		return domain.ErrOrderVersionConflict
	case errors.Is(err, repository.ErrCanonicalExecutionConflict):
		return domain.ErrCanonicalExecutionConflict
	case errors.Is(err, repository.ErrExecutionPartitionOwnershipLost):
		return domain.ErrExecutionPartitionOwnershipLost
	case errors.Is(err, repository.ErrExecutionPartitionMismatch):
		return domain.ErrExecutionPartitionMismatch
	case errors.Is(err, repository.ErrInvalidPartitionLease):
		return domain.ErrInvalidPartitionLease
	case errors.Is(err, repository.ErrPartitionLeaseHeld):
		return domain.ErrPartitionLeaseHeld
	case errors.Is(err, repository.ErrPartitionLeaseLost):
		return domain.ErrPartitionLeaseLost
	case errors.Is(err, repository.ErrMatchingCommandClaimLost):
		return domain.ErrMatchingCommandClaimLost
	default:
		return err
	}
}

func clonePointer[T any](value *T) *T {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func toOrderRecord(v *domain.Order) model.Order {
	if v == nil {
		return model.Order{}
	}
	return model.Order{ID: v.ID, UserID: v.UserID, IdempotencyKey: v.IdempotencyKey, RequestHash: v.RequestHash, Symbol: v.Symbol, Side: model.OrderSide(v.Side), Type: model.OrderType(v.Type), TimeInForce: model.TimeInForce(v.TimeInForce), ExpireAt: clonePointer(v.ExpireAt), Status: model.OrderStatus(v.Status), Quantity: v.Quantity, FilledQuantity: v.FilledQuantity, LimitPricePaise: clonePointer(v.LimitPricePaise), AverageFillPricePaise: clonePointer(v.AverageFillPricePaise), ReservedCashPaise: v.ReservedCashPaise, ReservedQuantity: v.ReservedQuantity, RejectCode: clonePointer(v.RejectCode), CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, AcceptedAt: clonePointer(v.AcceptedAt), ClosedAt: clonePointer(v.ClosedAt), Version: v.Version}
}
func fromOrderRecord(v model.Order) domain.Order {
	return domain.Order{ID: v.ID, UserID: v.UserID, IdempotencyKey: v.IdempotencyKey, RequestHash: v.RequestHash, Symbol: v.Symbol, Side: domain.OrderSide(v.Side), Type: domain.OrderType(v.Type), TimeInForce: domain.TimeInForce(v.TimeInForce), ExpireAt: clonePointer(v.ExpireAt), Status: domain.OrderStatus(v.Status), Quantity: v.Quantity, FilledQuantity: v.FilledQuantity, LimitPricePaise: clonePointer(v.LimitPricePaise), AverageFillPricePaise: clonePointer(v.AverageFillPricePaise), ReservedCashPaise: v.ReservedCashPaise, ReservedQuantity: v.ReservedQuantity, RejectCode: clonePointer(v.RejectCode), CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, AcceptedAt: clonePointer(v.AcceptedAt), ClosedAt: clonePointer(v.ClosedAt), Version: v.Version}
}
func toFillRecord(v *domain.Fill) model.Fill {
	if v == nil {
		return model.Fill{}
	}
	return model.Fill{ID: v.ID, ExecutionID: v.ExecutionID, CanonicalExecutionID: clonePointer(v.CanonicalExecutionID), OrderID: v.OrderID, Quantity: v.Quantity, PricePaise: v.PricePaise, ExecutedAt: v.ExecutedAt, CreatedAt: v.CreatedAt}
}
func fromFillRecord(v model.Fill) domain.Fill {
	return domain.Fill{ID: v.ID, ExecutionID: v.ExecutionID, CanonicalExecutionID: clonePointer(v.CanonicalExecutionID), OrderID: v.OrderID, Quantity: v.Quantity, PricePaise: v.PricePaise, ExecutedAt: v.ExecutedAt, CreatedAt: v.CreatedAt}
}
func toExecutionRecord(v *domain.ExecutionEvent) *model.ExecutionEvent {
	if v == nil {
		return nil
	}
	return &model.ExecutionEvent{ID: v.ID, Symbol: v.Symbol, BuyOrderID: v.BuyOrderID, SellOrderID: v.SellOrderID, Quantity: v.Quantity, PricePaise: v.PricePaise, NotionalPaise: v.NotionalPaise, ExecutedAt: v.ExecutedAt, CreatedAt: v.CreatedAt}
}
func fromExecutionRecord(v model.ExecutionEvent) domain.ExecutionEvent {
	return domain.ExecutionEvent{ID: v.ID, Symbol: v.Symbol, BuyOrderID: v.BuyOrderID, SellOrderID: v.SellOrderID, Quantity: v.Quantity, PricePaise: v.PricePaise, NotionalPaise: v.NotionalPaise, ExecutedAt: v.ExecutedAt, CreatedAt: v.CreatedAt}
}
func toWalletOperationRecord(v *domain.WalletOperation) model.WalletOperation {
	if v == nil {
		return model.WalletOperation{}
	}
	return model.WalletOperation{ID: v.ID, OrderID: v.OrderID, UserID: v.UserID, Type: model.WalletOperationType(v.Type), Status: model.WalletOperationStatus(v.Status), AmountPaise: v.AmountPaise, IdempotencyKey: v.IdempotencyKey, Attempts: v.Attempts, AvailableAt: v.AvailableAt, LockedUntil: clonePointer(v.LockedUntil), ClaimToken: clonePointer(v.ClaimToken), LastErrorCode: clonePointer(v.LastErrorCode), CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}
func fromWalletOperationRecord(v model.WalletOperation) domain.WalletOperation {
	return domain.WalletOperation{ID: v.ID, OrderID: v.OrderID, UserID: v.UserID, Type: domain.WalletOperationType(v.Type), Status: domain.WalletOperationStatus(v.Status), AmountPaise: v.AmountPaise, IdempotencyKey: v.IdempotencyKey, Attempts: v.Attempts, AvailableAt: v.AvailableAt, LockedUntil: clonePointer(v.LockedUntil), ClaimToken: clonePointer(v.ClaimToken), LastErrorCode: clonePointer(v.LastErrorCode), CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}
func toPortfolioOperationRecord(v *domain.PortfolioOperation) model.PortfolioOperation {
	if v == nil {
		return model.PortfolioOperation{}
	}
	return model.PortfolioOperation{ID: v.ID, OrderID: v.OrderID, UserID: v.UserID, Type: model.PortfolioOperationType(v.Type), Status: model.PortfolioOperationStatus(v.Status), Symbol: v.Symbol, Quantity: v.Quantity, IdempotencyKey: v.IdempotencyKey, Attempts: v.Attempts, AvailableAt: v.AvailableAt, LockedUntil: clonePointer(v.LockedUntil), ClaimToken: clonePointer(v.ClaimToken), LastErrorCode: clonePointer(v.LastErrorCode), CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}
func fromPortfolioOperationRecord(v model.PortfolioOperation) domain.PortfolioOperation {
	return domain.PortfolioOperation{ID: v.ID, OrderID: v.OrderID, UserID: v.UserID, Type: domain.PortfolioOperationType(v.Type), Status: domain.PortfolioOperationStatus(v.Status), Symbol: v.Symbol, Quantity: v.Quantity, IdempotencyKey: v.IdempotencyKey, Attempts: v.Attempts, AvailableAt: v.AvailableAt, LockedUntil: clonePointer(v.LockedUntil), ClaimToken: clonePointer(v.ClaimToken), LastErrorCode: clonePointer(v.LastErrorCode), CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}
func toMatchingCommandRecord(v *domain.MatchingCommand) model.MatchingCommand {
	if v == nil {
		return model.MatchingCommand{}
	}
	return model.MatchingCommand{ID: v.ID, OrderID: v.OrderID, Symbol: v.Symbol, PartitionID: v.PartitionID, Status: model.MatchingCommandStatus(v.Status), Attempts: v.Attempts, AvailableAt: v.AvailableAt, ClaimedAt: clonePointer(v.ClaimedAt), LockedUntil: clonePointer(v.LockedUntil), ClaimToken: clonePointer(v.ClaimToken), LastErrorCode: clonePointer(v.LastErrorCode), FinishedAt: clonePointer(v.FinishedAt), CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}
func fromMatchingCommandRecord(v model.MatchingCommand) domain.MatchingCommand {
	return domain.MatchingCommand{ID: v.ID, OrderID: v.OrderID, Symbol: v.Symbol, PartitionID: v.PartitionID, Status: domain.MatchingCommandStatus(v.Status), Attempts: v.Attempts, AvailableAt: v.AvailableAt, ClaimedAt: clonePointer(v.ClaimedAt), LockedUntil: clonePointer(v.LockedUntil), ClaimToken: clonePointer(v.ClaimToken), LastErrorCode: clonePointer(v.LastErrorCode), FinishedAt: clonePointer(v.FinishedAt), CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}

func ToDomainOrder(v model.Order) domain.Order      { return fromOrderRecord(v) }
func ToPersistenceOrder(v domain.Order) model.Order { return toOrderRecord(&v) }

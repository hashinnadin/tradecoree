package usecase

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/google/uuid"
	out "github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

const (
	DefaultRecoveryBatchSize  = 100
	maxRecoveryFindingSamples = 100
)

var ErrRecoveryRepository = errors.New("order recovery repository failure")

type RecoveryInconsistency string

const (
	RecoveryInvalidOrderQuantity       RecoveryInconsistency = "INVALID_ORDER_QUANTITY"
	RecoveryInvalidFilledQuantity      RecoveryInconsistency = "INVALID_FILLED_QUANTITY"
	RecoveryFillQuantityMismatch       RecoveryInconsistency = "FILL_QUANTITY_MISMATCH"
	RecoveryInvalidFillAggregate       RecoveryInconsistency = "INVALID_FILL_AGGREGATE"
	RecoveryActiveOrderFullyFilled     RecoveryInconsistency = "ACTIVE_ORDER_FULLY_FILLED"
	RecoveryNonExecutableOrderHasFills RecoveryInconsistency = "NON_EXECUTABLE_ORDER_HAS_FILLS"
	RecoveryOpenOrderHasFills          RecoveryInconsistency = "OPEN_ORDER_HAS_FILLS"
	RecoveryPartialQuantityInvalid     RecoveryInconsistency = "PARTIAL_STATUS_QUANTITY_INCONSISTENT"
)

type RecoveryFinding struct {
	OrderID         uuid.UUID
	Status          domain.OrderStatus
	Inconsistencies []RecoveryInconsistency
}

type RecoverySummary struct {
	Cutoff                time.Time
	StartedAt             time.Time
	FinishedAt            time.Time
	Duration              time.Duration
	ScannedOrders         int64
	ConsistentOrders      int64
	InconsistentOrders    int64
	CountsByStatus        map[domain.OrderStatus]int64
	CountsByInconsistency map[RecoveryInconsistency]int64
	ScanErrors            int64
	Findings              []RecoveryFinding
	FindingsTruncated     bool
}

type RecoveryUseCase struct {
	orders    out.RecoveryRepository
	batchSize int
}

func NewRecoveryUseCase(orders out.RecoveryRepository, batchSize int) *RecoveryUseCase {
	if batchSize <= 0 {
		batchSize = DefaultRecoveryBatchSize
	}
	if batchSize > out.MaxRecoveryBatchSize {
		batchSize = out.MaxRecoveryBatchSize
	}
	return &RecoveryUseCase{orders: orders, batchSize: batchSize}
}

// Run performs a read-only scan. It never changes orders, creates fills, or
// invokes execution or external service integrations.
func (s *RecoveryUseCase) Run(ctx context.Context) (summary RecoverySummary, err error) {
	started := time.Now().UTC()
	summary = RecoverySummary{
		StartedAt:             started,
		CountsByStatus:        make(map[domain.OrderStatus]int64),
		CountsByInconsistency: make(map[RecoveryInconsistency]int64),
		Findings:              make([]RecoveryFinding, 0),
	}
	defer func() {
		summary.FinishedAt = time.Now().UTC()
		summary.Duration = summary.FinishedAt.Sub(started)
	}()

	var cutoff time.Time
	var cursor out.RecoveryCursor
	for {
		page, pageErr := s.orders.GetOrdersForRecovery(ctx, cutoff, cursor, s.batchSize)
		if pageErr != nil {
			summary.ScanErrors++
			return summary, fmt.Errorf("%w: load recovery page: %w", ErrRecoveryRepository, pageErr)
		}
		if cutoff.IsZero() {
			cutoff = page.Cutoff
			summary.Cutoff = page.Cutoff
		}
		if len(page.Orders) == 0 {
			return summary, nil
		}

		for _, record := range page.Orders {
			order := record.Order
			if domain.IsTerminalOrderStatus(order.Status) || !isRecoveryEligibleStatus(order.Status) {
				continue
			}
			summary.ScannedOrders++
			summary.CountsByStatus[order.Status]++
			inconsistencies := classifyRecoveryRecord(record)
			if len(inconsistencies) == 0 {
				summary.ConsistentOrders++
				continue
			}
			summary.InconsistentOrders++
			for _, inconsistency := range inconsistencies {
				summary.CountsByInconsistency[inconsistency]++
			}
			if len(summary.Findings) < maxRecoveryFindingSamples {
				summary.Findings = append(summary.Findings, RecoveryFinding{
					OrderID:         order.ID,
					Status:          order.Status,
					Inconsistencies: inconsistencies,
				})
			} else {
				summary.FindingsTruncated = true
			}
		}

		last := page.Orders[len(page.Orders)-1].Order
		cursor = out.RecoveryCursor{CreatedAt: last.CreatedAt, ID: last.ID, HasValue: true}
		if len(page.Orders) < s.batchSize {
			return summary, nil
		}
	}
}

func isRecoveryEligibleStatus(status domain.OrderStatus) bool {
	switch status {
	case domain.OrderStatusPending, domain.OrderStatusReserved, domain.OrderStatusOpen, domain.OrderStatusPartiallyFilled:
		return true
	default:
		return false
	}
}

func IsRecoveryEligibleStatus(status domain.OrderStatus) bool {
	return isRecoveryEligibleStatus(status)
}

func classifyRecoveryRecord(record out.RecoveryOrderRecord) []RecoveryInconsistency {
	order := record.Order
	findings := make([]RecoveryInconsistency, 0, 3)
	if order.Quantity <= 0 {
		findings = append(findings, RecoveryInvalidOrderQuantity)
	}
	if order.FilledQuantity < 0 || order.FilledQuantity > order.Quantity {
		findings = append(findings, RecoveryInvalidFilledQuantity)
	}

	fillTotal, ok := new(big.Int).SetString(record.FillQuantity, 10)
	if !ok || fillTotal.Sign() < 0 {
		findings = append(findings, RecoveryInvalidFillAggregate)
		fillTotal = new(big.Int)
	}
	orderFilled := big.NewInt(order.FilledQuantity)
	if fillTotal.Cmp(orderFilled) != 0 {
		findings = append(findings, RecoveryFillQuantityMismatch)
	}

	if order.Quantity > 0 && order.FilledQuantity == order.Quantity {
		findings = append(findings, RecoveryActiveOrderFullyFilled)
	}
	switch order.Status {
	case domain.OrderStatusPending, domain.OrderStatusReserved:
		if order.FilledQuantity != 0 || fillTotal.Sign() != 0 || record.FillCount != 0 {
			findings = append(findings, RecoveryNonExecutableOrderHasFills)
		}
	case domain.OrderStatusOpen:
		if order.FilledQuantity != 0 || fillTotal.Sign() != 0 || record.FillCount != 0 {
			findings = append(findings, RecoveryOpenOrderHasFills)
		}
	case domain.OrderStatusPartiallyFilled:
		if order.FilledQuantity <= 0 || order.FilledQuantity >= order.Quantity {
			findings = append(findings, RecoveryPartialQuantityInvalid)
		}
	}
	return findings
}

func ClassifyRecoveryRecord(record out.RecoveryOrderRecord) []RecoveryInconsistency {
	return classifyRecoveryRecord(record)
}

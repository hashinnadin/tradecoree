package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/application/usecase"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
	compatpostgres "github.com/hashinnadin/TradeCore/services/trading/internal/compat/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/repository"
)

const (
	DefaultRecoveryBatchSize  = usecase.DefaultRecoveryBatchSize
	maxRecoveryFindingSamples = 100
)

var ErrRecoveryRepository = usecase.ErrRecoveryRepository

type RecoveryInconsistency = usecase.RecoveryInconsistency

const (
	RecoveryInvalidOrderQuantity       = usecase.RecoveryInvalidOrderQuantity
	RecoveryInvalidFilledQuantity      = usecase.RecoveryInvalidFilledQuantity
	RecoveryFillQuantityMismatch       = usecase.RecoveryFillQuantityMismatch
	RecoveryInvalidFillAggregate       = usecase.RecoveryInvalidFillAggregate
	RecoveryActiveOrderFullyFilled     = usecase.RecoveryActiveOrderFullyFilled
	RecoveryNonExecutableOrderHasFills = usecase.RecoveryNonExecutableOrderHasFills
	RecoveryOpenOrderHasFills          = usecase.RecoveryOpenOrderHasFills
	RecoveryPartialQuantityInvalid     = usecase.RecoveryPartialQuantityInvalid
)

type RecoveryFinding struct {
	OrderID         uuid.UUID
	Status          model.OrderStatus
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
	CountsByStatus        map[model.OrderStatus]int64
	CountsByInconsistency map[RecoveryInconsistency]int64
	ScanErrors            int64
	Findings              []RecoveryFinding
	FindingsTruncated     bool
}

type RecoveryStore interface {
	GetOrdersForRecovery(context.Context, time.Time, repository.RecoveryCursor, int) (repository.RecoveryOrderPage, error)
}

type RecoveryService struct {
	store   RecoveryStore
	usecase *usecase.RecoveryUseCase
}

func NewRecoveryService(store RecoveryStore, batchSize int) *RecoveryService {
	return &RecoveryService{store: store, usecase: usecase.NewRecoveryUseCase(compatpostgres.NewRecoveryStoreAdapter(store), batchSize)}
}

func (s *RecoveryService) Run(ctx context.Context) (RecoverySummary, error) {
	summary, err := s.usecase.Run(ctx)
	result := RecoverySummary{
		Cutoff: summary.Cutoff, StartedAt: summary.StartedAt, FinishedAt: summary.FinishedAt,
		Duration: summary.Duration, ScannedOrders: summary.ScannedOrders, ConsistentOrders: summary.ConsistentOrders,
		InconsistentOrders: summary.InconsistentOrders, CountsByStatus: make(map[model.OrderStatus]int64),
		CountsByInconsistency: summary.CountsByInconsistency, ScanErrors: summary.ScanErrors,
		FindingsTruncated: summary.FindingsTruncated, Findings: make([]RecoveryFinding, len(summary.Findings)),
	}
	for status, count := range summary.CountsByStatus {
		result.CountsByStatus[model.OrderStatus(status)] = count
	}
	for i, finding := range summary.Findings {
		result.Findings[i] = RecoveryFinding{OrderID: finding.OrderID, Status: model.OrderStatus(finding.Status), Inconsistencies: finding.Inconsistencies}
	}
	return result, err
}

func isRecoveryEligibleStatus(status model.OrderStatus) bool {
	return usecase.IsRecoveryEligibleStatus(domain.OrderStatus(status))
}
func classifyRecoveryRecord(record repository.RecoveryOrderRecord) []RecoveryInconsistency {
	return usecase.ClassifyRecoveryRecord(out.RecoveryOrderRecord{Order: compatpostgres.ToDomainOrder(record.Order), FillQuantity: record.FillQuantity, FillCount: record.FillCount})
}

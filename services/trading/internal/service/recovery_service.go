package service

import (
	"context"

	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/application/usecase"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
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

type RecoveryFinding = usecase.RecoveryFinding
type RecoverySummary = usecase.RecoverySummary
type RecoveryStore = out.RecoveryRepository

type RecoveryService struct {
	store   RecoveryStore
	usecase *usecase.RecoveryUseCase
}

func NewRecoveryService(store RecoveryStore, batchSize int) *RecoveryService {
	return &RecoveryService{store: store, usecase: usecase.NewRecoveryUseCase(store, batchSize)}
}

func (s *RecoveryService) Run(ctx context.Context) (RecoverySummary, error) {
	return s.usecase.Run(ctx)
}

func isRecoveryEligibleStatus(status domain.OrderStatus) bool {
	return usecase.IsRecoveryEligibleStatus(status)
}
func classifyRecoveryRecord(record out.RecoveryOrderRecord) []RecoveryInconsistency {
	return usecase.ClassifyRecoveryRecord(record)
}

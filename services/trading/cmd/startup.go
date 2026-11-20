package main

import (
	"context"
	"errors"

	"github.com/hashinnadin/TradeCore/services/trading/internal/service"
)

var errExpiryWorkerAlreadyStarted = errors.New("order expiry worker already started")

type orderRecoveryRunner interface {
	Run(context.Context) (service.RecoverySummary, error)
}

type expiryWorkerStarter interface {
	Start(context.Context) bool
}

// runRecoveryBeforeExpiry enforces startup ordering and prevents expiry
// processing from starting when recovery could not complete successfully.
func runRecoveryBeforeExpiry(
	ctx context.Context,
	recovery orderRecoveryRunner,
	expiry expiryWorkerStarter,
	report func(service.RecoverySummary),
) (service.RecoverySummary, error) {
	summary, err := recovery.Run(ctx)
	if report != nil {
		report(summary)
	}
	if err != nil {
		return summary, err
	}
	if !expiry.Start(ctx) {
		return summary, errExpiryWorkerAlreadyStarted
	}
	return summary, nil
}

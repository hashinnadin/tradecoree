package main

import (
	"context"
	"errors"

	"github.com/hashinnadin/TradeCore/services/trading/application/usecase"
	"github.com/hashinnadin/TradeCore/services/trading/internal/config"
)

var errExpiryWorkerAlreadyStarted = errors.New("order expiry worker already started")
var errWalletOperationWorkerAlreadyStarted = errors.New("wallet operation worker already started")

type tradingStartupConfig struct {
	MatchingWorker config.MatchingWorkerConfig
}

func loadTradingStartupConfig() (tradingStartupConfig, error) {
	matchingWorker, err := config.LoadMatchingWorkerConfig()
	if err != nil {
		return tradingStartupConfig{}, err
	}
	return tradingStartupConfig{MatchingWorker: matchingWorker}, nil
}

type orderRecoveryRunner interface {
	Run(context.Context) (usecase.RecoverySummary, error)
}

type expiryWorkerStarter interface {
	Start(context.Context) bool
}

type walletOperationWorkerStarter interface {
	Start(context.Context) bool
}

type portfolioOperationWorkerStarter interface {
	Start(context.Context) bool
}

// runRecoveryBeforeExpiry enforces startup ordering and prevents expiry
// processing from starting when recovery could not complete successfully.
func runRecoveryBeforeExpiry(
	ctx context.Context,
	recovery orderRecoveryRunner,
	expiry expiryWorkerStarter,
	report func(usecase.RecoverySummary),
) (usecase.RecoverySummary, error) {
	return runRecoveryBeforeAllWorkers(ctx, recovery, expiry, nil, nil, report)
}

func runRecoveryBeforeWorkers(
	ctx context.Context,
	recovery orderRecoveryRunner,
	expiry expiryWorkerStarter,
	wallet walletOperationWorkerStarter,
	report func(usecase.RecoverySummary),
) (usecase.RecoverySummary, error) {
	return runRecoveryBeforeAllWorkers(ctx, recovery, expiry, wallet, nil, report)
}

func runRecoveryBeforeAllWorkers(
	ctx context.Context,
	recovery orderRecoveryRunner,
	expiry expiryWorkerStarter,
	wallet walletOperationWorkerStarter,
	portfolio portfolioOperationWorkerStarter,
	report func(usecase.RecoverySummary),
) (usecase.RecoverySummary, error) {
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
	if wallet != nil && !wallet.Start(ctx) {
		return summary, errWalletOperationWorkerAlreadyStarted
	}
	if portfolio != nil && !portfolio.Start(ctx) {
		return summary, errPortfolioOperationWorkerAlreadyStarted
	}
	return summary, nil
}

var errPortfolioOperationWorkerAlreadyStarted = errors.New("Portfolio operation worker already started")

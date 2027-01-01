package worker

import (
	"context"
	"fmt"
	"log"
	"math"
	"sync/atomic"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

const portfolioOperationPollInterval = time.Second

type PortfolioOperationWorker struct {
	store    out.PortfolioOperationStore
	client   out.PortfolioClient
	timeout  time.Duration
	lease    time.Duration
	interval time.Duration
	started  atomic.Bool
}

func NewPortfolioOperationWorker(store out.PortfolioOperationStore, client out.PortfolioClient, timeout, lease time.Duration) *PortfolioOperationWorker {
	return &PortfolioOperationWorker{store: store, client: client, timeout: timeout, lease: lease, interval: portfolioOperationPollInterval}
}

func (w *PortfolioOperationWorker) Start(ctx context.Context) bool {
	if !w.started.CompareAndSwap(false, true) {
		return false
	}
	go w.run(ctx)
	return true
}

func (w *PortfolioOperationWorker) run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	w.process(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.process(ctx)
		}
	}
}

func (w *PortfolioOperationWorker) process(ctx context.Context) {
	for i := 0; i < 100; i++ {
		operation, err := w.store.ClaimNext(ctx, w.lease)
		if err != nil {
			log.Printf("Trading Portfolio operation claim failed: %v", err)
			return
		}
		if operation == nil {
			return
		}
		if err := w.processOne(ctx, operation); err != nil {
			log.Printf("Trading Portfolio operation %s failed: %v", operation.ID, err)
		}
	}
}

func (w *PortfolioOperationWorker) processOne(parent context.Context, operation *domain.PortfolioOperation) error {
	ctx, cancel := context.WithTimeout(parent, w.timeout)
	defer cancel()
	var err error
	switch operation.Type {
	case domain.PortfolioOperationReserve:
		err = w.client.ReserveShares(ctx, out.PortfolioReservationRequest{
			UserID: operation.UserID, OrderID: operation.OrderID, Symbol: operation.Symbol,
			Quantity: operation.Quantity, IdempotencyKey: operation.IdempotencyKey,
		})
	case domain.PortfolioOperationRelease:
		err = w.client.ReleaseShares(ctx, out.PortfolioReleaseRequest{
			UserID: operation.UserID, OrderID: operation.OrderID, Symbol: operation.Symbol,
			Quantity: operation.Quantity, IdempotencyKey: operation.IdempotencyKey,
		})
	default:
		return w.store.FailPermanently(parent, operation, "UNSUPPORTED_PORTFOLIO_OPERATION")
	}
	if err == nil {
		if operation.Type == domain.PortfolioOperationReserve {
			return w.store.CompleteReservation(parent, operation)
		}
		return w.store.CompleteRelease(parent, operation)
	}
	if parent.Err() != nil {
		return parent.Err()
	}

	code, retryable := operationClientFailure(err)
	if retryable {
		if retryErr := w.store.Retry(parent, operation, code, portfolioRetryDelay(operation.Attempts)); retryErr != nil {
			return fmt.Errorf("Portfolio RPC %s; retry scheduling failed: %w", code, retryErr)
		}
		return nil
	}
	if operation.Type == domain.PortfolioOperationReserve {
		rejectCode := "PORTFOLIO_RESERVATION_REJECTED"
		if code == "FailedPrecondition" {
			rejectCode = "INSUFFICIENT_SHARES"
		}
		return w.store.FailReservation(parent, operation, code, rejectCode)
	}
	return w.store.FailPermanently(parent, operation, code)
}

func portfolioRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	shift := attempt - 1
	if shift > 8 {
		shift = 8
	}
	seconds := math.Min(float64(uint64(1)<<shift), 300)
	return time.Duration(seconds) * time.Second
}

package worker

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"sync/atomic"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/application/port/out"
	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

const walletOperationPollInterval = time.Second

type WalletOperationWorker struct {
	store    out.WalletOperationStore
	client   out.WalletClient
	timeout  time.Duration
	lease    time.Duration
	interval time.Duration
	started  atomic.Bool
}

func NewWalletOperationWorker(store out.WalletOperationStore, client out.WalletClient, timeout, lease time.Duration) *WalletOperationWorker {
	return &WalletOperationWorker{store: store, client: client, timeout: timeout, lease: lease, interval: walletOperationPollInterval}
}

func (w *WalletOperationWorker) Start(ctx context.Context) bool {
	if !w.started.CompareAndSwap(false, true) {
		return false
	}
	go w.run(ctx)
	return true
}

func (w *WalletOperationWorker) run(ctx context.Context) {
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

func (w *WalletOperationWorker) process(ctx context.Context) {
	for i := 0; i < 100; i++ {
		operation, err := w.store.ClaimNext(ctx, w.lease)
		if err != nil {
			log.Printf("Trading Wallet operation claim failed: %v", err)
			return
		}
		if operation == nil {
			return
		}
		if err := w.processOne(ctx, operation); err != nil {
			log.Printf("Trading Wallet operation %s failed: %v", operation.ID, err)
		}
	}
}

func (w *WalletOperationWorker) processOne(parent context.Context, operation *domain.WalletOperation) error {
	ctx, cancel := context.WithTimeout(parent, w.timeout)
	defer cancel()
	var err error
	switch operation.Type {
	case domain.WalletOperationReserve:
		err = w.client.ReserveFunds(ctx, out.WalletReservationRequest{
			UserID: operation.UserID, OrderID: operation.OrderID, AmountPaise: operation.AmountPaise,
			IdempotencyKey: operation.IdempotencyKey,
		})
	case domain.WalletOperationRelease:
		err = w.client.ReleaseFunds(ctx, out.WalletReleaseRequest{
			UserID: operation.UserID, OrderID: operation.OrderID, AmountPaise: operation.AmountPaise,
			IdempotencyKey: operation.IdempotencyKey,
		})
	default:
		return w.store.FailPermanently(parent, operation, "UNSUPPORTED_WALLET_OPERATION")
	}
	if err == nil {
		if operation.Type == domain.WalletOperationReserve {
			return w.store.CompleteReservation(parent, operation)
		}
		return w.store.CompleteRelease(parent, operation)
	}
	if parent.Err() != nil {
		return parent.Err()
	}

	code, retryable := operationClientFailure(err)
	if retryable {
		if retryErr := w.store.Retry(parent, operation, code, walletRetryDelay(operation.Attempts)); retryErr != nil {
			return fmt.Errorf("Wallet RPC %s; retry scheduling failed: %w", code, retryErr)
		}
		return nil
	}
	if operation.Type == domain.WalletOperationReserve {
		rejectCode := "WALLET_RESERVATION_REJECTED"
		if code == "FailedPrecondition" {
			rejectCode = "INSUFFICIENT_FUNDS"
		}
		return w.store.FailReservation(parent, operation, code, rejectCode)
	}
	return w.store.FailPermanently(parent, operation, code)
}

func walletRetryDelay(attempt int) time.Duration {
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

func operationClientFailure(err error) (string, bool) {
	var clientErr *out.OperationClientError
	if errors.As(err, &clientErr) {
		return clientErr.Code, clientErr.Retryable
	}
	// Preserve the old gRPC status behavior for an unclassified Unknown error.
	return "Unknown", true
}

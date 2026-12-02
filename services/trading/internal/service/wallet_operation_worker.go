package service

import (
	"context"
	"fmt"
	"log"
	"math"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/internal/config"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	walletv1 "github.com/hashinnadin/TradeCore/services/wallet/gen/wallet/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type WalletOperationStore interface {
	ClaimNext(context.Context, time.Duration) (*model.WalletOperation, error)
	Retry(context.Context, *model.WalletOperation, string, time.Duration) error
	CompleteReservation(context.Context, *model.WalletOperation) error
	FailReservation(context.Context, *model.WalletOperation, string, string) error
	CompleteRelease(context.Context, *model.WalletOperation) error
	FailPermanently(context.Context, *model.WalletOperation, string) error
}

type WalletOperationsClient interface {
	ReserveFunds(context.Context, *walletv1.ReserveFundsRequest, ...grpc.CallOption) (*walletv1.ReserveFundsResponse, error)
	ReleaseFunds(context.Context, *walletv1.ReleaseFundsRequest, ...grpc.CallOption) (*walletv1.ReleaseFundsResponse, error)
}

type WalletOperationWorker struct {
	store    WalletOperationStore
	client   WalletOperationsClient
	timeout  time.Duration
	lease    time.Duration
	interval time.Duration
	started  atomic.Bool
}

func NewWalletOperationWorker(store WalletOperationStore, client WalletOperationsClient, cfg config.WalletGRPCConfig) *WalletOperationWorker {
	return &WalletOperationWorker{store: store, client: client, timeout: cfg.Timeout, lease: cfg.Lease, interval: time.Second}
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

func (w *WalletOperationWorker) processOne(parent context.Context, operation *model.WalletOperation) error {
	ctx, cancel := context.WithTimeout(parent, w.timeout)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", operation.UserID.String())
	var err error
	switch operation.Type {
	case model.WalletOperationReserve:
		_, err = w.client.ReserveFunds(ctx, &walletv1.ReserveFundsRequest{
			OrderId: operation.OrderID.String(), Amount: formatINR(operation.AmountPaise), IdempotencyKey: operation.IdempotencyKey,
		})
	case model.WalletOperationRelease:
		_, err = w.client.ReleaseFunds(ctx, &walletv1.ReleaseFundsRequest{
			OrderId: operation.OrderID.String(), Amount: formatINR(operation.AmountPaise), IdempotencyKey: operation.IdempotencyKey,
		})
	default:
		return w.store.FailPermanently(parent, operation, "UNSUPPORTED_WALLET_OPERATION")
	}
	if err == nil {
		if operation.Type == model.WalletOperationReserve {
			return w.store.CompleteReservation(parent, operation)
		}
		return w.store.CompleteRelease(parent, operation)
	}
	if parent.Err() != nil {
		// Leave the lease to expire after shutdown/cancellation. The durable
		// request will be claimed and retried by the next worker process.
		return parent.Err()
	}

	code := status.Code(err)
	if isTransientWalletError(code) {
		delay := walletRetryDelay(operation.Attempts)
		if retryErr := w.store.Retry(parent, operation, code.String(), delay); retryErr != nil {
			return fmt.Errorf("Wallet RPC %s; retry scheduling failed: %w", code, retryErr)
		}
		return nil
	}
	if operation.Type == model.WalletOperationReserve {
		rejectCode := "WALLET_RESERVATION_REJECTED"
		if code == codes.FailedPrecondition {
			rejectCode = "INSUFFICIENT_FUNDS"
		}
		return w.store.FailReservation(parent, operation, code.String(), rejectCode)
	}
	return w.store.FailPermanently(parent, operation, code.String())
}

func isTransientWalletError(code codes.Code) bool {
	switch code {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Aborted, codes.Internal, codes.Unknown:
		return true
	default:
		return false
	}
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

func formatINR(paise int64) string {
	return strconv.FormatInt(paise/100, 10) + fmt.Sprintf(".%02d", paise%100)
}

func DialWalletGRPC(cfg config.WalletGRPCConfig) (*grpc.ClientConn, walletv1.WalletServiceClient, error) {
	if cfg.TLS == nil || cfg.Address == "" {
		return nil, nil, fmt.Errorf("Wallet gRPC address and TLS configuration are required")
	}
	conn, err := grpc.NewClient(cfg.Address, grpc.WithTransportCredentials(credentials.NewTLS(cfg.TLS)))
	if err != nil {
		return nil, nil, fmt.Errorf("create Wallet gRPC client: %w", err)
	}
	return conn, walletv1.NewWalletServiceClient(conn), nil
}

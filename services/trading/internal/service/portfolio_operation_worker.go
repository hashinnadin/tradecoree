package service

import (
	"context"
	"fmt"
	"log"
	"math"
	"sync/atomic"
	"time"

	portfoliov1 "github.com/hashinnadin/TradeCore/services/portfolio/gen/portfolio/v1"
	"github.com/hashinnadin/TradeCore/services/trading/internal/config"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type PortfolioOperationStore interface {
	ClaimNext(context.Context, time.Duration) (*model.PortfolioOperation, error)
	Retry(context.Context, *model.PortfolioOperation, string, time.Duration) error
	CompleteReservation(context.Context, *model.PortfolioOperation) error
	FailReservation(context.Context, *model.PortfolioOperation, string, string) error
	CompleteRelease(context.Context, *model.PortfolioOperation) error
	FailPermanently(context.Context, *model.PortfolioOperation, string) error
}

type PortfolioOperationsClient interface {
	ReserveShares(context.Context, *portfoliov1.ReserveSharesRequest, ...grpc.CallOption) (*portfoliov1.ShareReservationResponse, error)
	ReleaseShares(context.Context, *portfoliov1.ReleaseSharesRequest, ...grpc.CallOption) (*portfoliov1.ShareReservationResponse, error)
}

type PortfolioOperationWorker struct {
	store                    PortfolioOperationStore
	client                   PortfolioOperationsClient
	timeout, lease, interval time.Duration
	started                  atomic.Bool
}

func NewPortfolioOperationWorker(store PortfolioOperationStore, client PortfolioOperationsClient, cfg config.PortfolioGRPCConfig) *PortfolioOperationWorker {
	return &PortfolioOperationWorker{store: store, client: client, timeout: cfg.Timeout, lease: cfg.Lease, interval: time.Second}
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
		op, err := w.store.ClaimNext(ctx, w.lease)
		if err != nil {
			log.Printf("Trading Portfolio operation claim failed: %v", err)
			return
		}
		if op == nil {
			return
		}
		if err := w.processOne(ctx, op); err != nil {
			log.Printf("Trading Portfolio operation %s failed: %v", op.ID, err)
		}
	}
}

func (w *PortfolioOperationWorker) processOne(parent context.Context, op *model.PortfolioOperation) error {
	ctx, cancel := context.WithTimeout(parent, w.timeout)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "user-id", op.UserID.String())
	var err error
	switch op.Type {
	case model.PortfolioOperationReserve:
		_, err = w.client.ReserveShares(ctx, &portfoliov1.ReserveSharesRequest{OrderId: op.OrderID.String(), Symbol: op.Symbol, Quantity: op.Quantity, IdempotencyKey: op.IdempotencyKey})
	case model.PortfolioOperationRelease:
		_, err = w.client.ReleaseShares(ctx, &portfoliov1.ReleaseSharesRequest{OrderId: op.OrderID.String(), IdempotencyKey: op.IdempotencyKey})
	default:
		return w.store.FailPermanently(parent, op, "UNSUPPORTED_PORTFOLIO_OPERATION")
	}
	if err == nil {
		if op.Type == model.PortfolioOperationReserve {
			return w.store.CompleteReservation(parent, op)
		}
		return w.store.CompleteRelease(parent, op)
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	code := status.Code(err)
	if isTransientPortfolioError(code) {
		if retryErr := w.store.Retry(parent, op, code.String(), portfolioRetryDelay(op.Attempts)); retryErr != nil {
			return fmt.Errorf("Portfolio RPC %s; retry scheduling failed: %w", code, retryErr)
		}
		return nil
	}
	if op.Type == model.PortfolioOperationReserve {
		rejectCode := "PORTFOLIO_RESERVATION_REJECTED"
		if code == codes.FailedPrecondition {
			rejectCode = "INSUFFICIENT_SHARES"
		}
		return w.store.FailReservation(parent, op, code.String(), rejectCode)
	}
	return w.store.FailPermanently(parent, op, code.String())
}

func isTransientPortfolioError(code codes.Code) bool {
	switch code {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Aborted, codes.Internal, codes.Unknown:
		return true
	default:
		return false
	}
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

func DialPortfolioGRPC(cfg config.PortfolioGRPCConfig) (*grpc.ClientConn, portfoliov1.PortfolioServiceClient, error) {
	if cfg.TLS == nil || cfg.Address == "" {
		return nil, nil, fmt.Errorf("Portfolio gRPC address and TLS configuration are required")
	}
	conn, err := grpc.NewClient(cfg.Address, grpc.WithTransportCredentials(credentials.NewTLS(cfg.TLS)))
	if err != nil {
		return nil, nil, fmt.Errorf("create Portfolio gRPC client: %w", err)
	}
	return conn, portfoliov1.NewPortfolioServiceClient(conn), nil
}

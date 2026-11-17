package service

import (
	"context"
	"log"
	"sync/atomic"
	"time"
)

const defaultExpiryBatchSize = 100

type OrderExpirer interface {
	ExpireOrders(context.Context, time.Time, int) (int, error)
}

// OrderExpiryWorker runs one periodic expiry loop per process. Database
// compare-and-set updates make duplicate service replicas safe as well.
type OrderExpiryWorker struct {
	orders   OrderExpirer
	interval time.Duration
	batch    int
	started  atomic.Bool
}

func NewOrderExpiryWorker(orders OrderExpirer, interval time.Duration, batchSize int) *OrderExpiryWorker {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if batchSize <= 0 {
		batchSize = defaultExpiryBatchSize
	}
	return &OrderExpiryWorker{orders: orders, interval: interval, batch: batchSize}
}

// Start refuses a second loop on the same worker instance.
func (w *OrderExpiryWorker) Start(ctx context.Context) bool {
	if !w.started.CompareAndSwap(false, true) {
		return false
	}
	go w.run(ctx)
	return true
}

func (w *OrderExpiryWorker) run(ctx context.Context) {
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

func (w *OrderExpiryWorker) process(ctx context.Context) {
	count, err := w.orders.ExpireOrders(ctx, time.Now().UTC(), w.batch)
	if err != nil {
		log.Printf("order expiry batch processed %d orders with errors: %v", count, err)
		return
	}
	if count > 0 {
		log.Printf("expired %d trading orders", count)
	}
}

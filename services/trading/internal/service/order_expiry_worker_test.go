package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type countingExpirer struct{ calls atomic.Int32 }

func (e *countingExpirer) ExpireOrders(context.Context, time.Time, int) (int, error) {
	e.calls.Add(1)
	return 0, nil
}

func TestOrderExpiryWorkerStartsOnlyOnce(t *testing.T) {
	expirer := &countingExpirer{}
	worker := NewOrderExpiryWorker(expirer, time.Hour, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !worker.Start(ctx) {
		t.Fatal("first Start() returned false")
	}
	if worker.Start(ctx) {
		t.Fatal("second Start() returned true")
	}
	deadline := time.Now().Add(time.Second)
	for expirer.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if expirer.calls.Load() == 0 {
		t.Fatal("worker did not process immediately on startup")
	}
}

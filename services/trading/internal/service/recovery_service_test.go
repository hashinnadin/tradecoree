package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	repository "github.com/hashinnadin/TradeCore/services/trading/adapters/outbound/postgres"
	"github.com/hashinnadin/TradeCore/services/trading/internal/model"
)

type fakeRecoveryStore struct {
	rows       []repository.RecoveryOrderRecord
	cutoff     time.Time
	pageErrors map[int]error
	calls      int
	cursors    []repository.RecoveryCursor
}

func (f *fakeRecoveryStore) GetOrdersForRecovery(
	_ context.Context,
	cutoff time.Time,
	cursor repository.RecoveryCursor,
	limit int,
) (repository.RecoveryOrderPage, error) {
	f.calls++
	f.cursors = append(f.cursors, cursor)
	if err := f.pageErrors[f.calls]; err != nil {
		return repository.RecoveryOrderPage{}, err
	}
	if cutoff.IsZero() {
		cutoff = f.cutoff
	}
	rows := make([]repository.RecoveryOrderRecord, 0)
	for _, row := range f.rows {
		if !isRecoveryEligibleStatus(row.Order.Status) || row.Order.CreatedAt.After(cutoff) {
			continue
		}
		if cursor.HasValue && (row.Order.CreatedAt.Before(cursor.CreatedAt) ||
			(row.Order.CreatedAt.Equal(cursor.CreatedAt) && bytes.Compare(row.Order.ID[:], cursor.ID[:]) <= 0)) {
			continue
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Order.CreatedAt.Equal(rows[j].Order.CreatedAt) {
			return bytes.Compare(rows[i].Order.ID[:], rows[j].Order.ID[:]) < 0
		}
		return rows[i].Order.CreatedAt.Before(rows[j].Order.CreatedAt)
	})
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return repository.RecoveryOrderPage{Cutoff: cutoff, Orders: rows}, nil
}

func TestRecoveryServiceClassifiesOrderAndFillConsistency(t *testing.T) {
	created := time.Date(2026, time.November, 18, 10, 0, 0, 0, time.UTC)
	store := &fakeRecoveryStore{cutoff: created.Add(time.Hour)}
	store.rows = []repository.RecoveryOrderRecord{
		{Order: recoveryOrder("pending", model.OrderStatusPending, 10, 0, created), FillQuantity: "0"},
		{Order: recoveryOrder("reserved", model.OrderStatusReserved, 10, 0, created), FillQuantity: "0"},
		{Order: recoveryOrder("open", model.OrderStatusOpen, 10, 0, created), FillQuantity: "0"},
		{Order: recoveryOrder("partial", model.OrderStatusPartiallyFilled, 10, 3, created), FillQuantity: "3", FillCount: 1},
		{Order: recoveryOrder("quantity-mismatch", model.OrderStatusPartiallyFilled, 10, 3, created), FillQuantity: "2", FillCount: 1},
		{Order: recoveryOrder("status-mismatch", model.OrderStatusOpen, 10, 2, created), FillQuantity: "2", FillCount: 1},
		{Order: recoveryOrder("terminal", model.OrderStatusFilled, 10, 10, created), FillQuantity: "10", FillCount: 1},
	}

	summary, err := NewRecoveryService(store, 3).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if summary.ScannedOrders != 6 || summary.ConsistentOrders != 4 || summary.InconsistentOrders != 2 {
		t.Fatalf("unexpected scan summary: %+v", summary)
	}
	if summary.CountsByStatus[model.OrderStatusPending] != 1 ||
		summary.CountsByStatus[model.OrderStatusReserved] != 1 ||
		summary.CountsByStatus[model.OrderStatusOpen] != 2 ||
		summary.CountsByStatus[model.OrderStatusPartiallyFilled] != 2 {
		t.Fatalf("unexpected status counts: %v", summary.CountsByStatus)
	}
	if summary.CountsByInconsistency[RecoveryFillQuantityMismatch] != 1 ||
		summary.CountsByInconsistency[RecoveryOpenOrderHasFills] != 1 {
		t.Fatalf("unexpected inconsistency counts: %v", summary.CountsByInconsistency)
	}
	if summary.Cutoff != store.cutoff || summary.Duration < 0 || summary.ScanErrors != 0 {
		t.Fatalf("unexpected scan metadata: %+v", summary)
	}
}

func TestRecoveryServiceUsesKeysetPaginationAndCutoff(t *testing.T) {
	created := time.Date(2026, time.November, 18, 10, 0, 0, 0, time.UTC)
	store := &fakeRecoveryStore{cutoff: created.Add(time.Hour)}
	for i := range 5 {
		store.rows = append(store.rows, repository.RecoveryOrderRecord{
			Order:        recoveryOrder(fmt.Sprintf("page-%d", i), model.OrderStatusOpen, 3, 0, created),
			FillQuantity: "0",
		})
	}
	store.rows = append(store.rows, repository.RecoveryOrderRecord{
		Order:        recoveryOrder("after-cutoff", model.OrderStatusOpen, 3, 0, created.Add(2*time.Hour)),
		FillQuantity: "0",
	})

	summary, err := NewRecoveryService(store, 2).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if summary.ScannedOrders != 5 || store.calls != 3 {
		t.Fatalf("scanned=%d page calls=%d, want 5 and 3", summary.ScannedOrders, store.calls)
	}
	if store.cursors[0].HasValue || !store.cursors[1].HasValue || !store.cursors[2].HasValue {
		t.Fatalf("unexpected cursor progression: %+v", store.cursors)
	}
}

func TestRecoveryServiceEmptyScan(t *testing.T) {
	store := &fakeRecoveryStore{cutoff: time.Now().UTC()}
	summary, err := NewRecoveryService(store, 10).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if summary.ScannedOrders != 0 || summary.ConsistentOrders != 0 || summary.InconsistentOrders != 0 || summary.ScanErrors != 0 {
		t.Fatalf("empty scan returned unexpected summary: %+v", summary)
	}
}

func TestRecoveryServiceReportsPageErrorsAndPreservesPartialSummary(t *testing.T) {
	created := time.Now().UTC()
	store := &fakeRecoveryStore{cutoff: created.Add(time.Minute), pageErrors: map[int]error{2: errors.New("fill aggregate query failed")}}
	for i := range 2 {
		store.rows = append(store.rows, repository.RecoveryOrderRecord{
			Order:        recoveryOrder(fmt.Sprintf("error-page-%d", i), model.OrderStatusOpen, 5, 0, created),
			FillQuantity: "0",
		})
	}
	summary, err := NewRecoveryService(store, 1).Run(context.Background())
	if err == nil || summary.ScanErrors != 1 || summary.ScannedOrders != 1 {
		t.Fatalf("Run() summary=%+v err=%v; want one scanned row and one scan error", summary, err)
	}
}

func TestRecoveryServiceIsReadOnlyAndSkipsTerminalOrders(t *testing.T) {
	created := time.Now().UTC()
	order := recoveryOrder("readonly", model.OrderStatusPartiallyFilled, 10, 2, created)
	terminal := recoveryOrder("terminal-readonly", model.OrderStatusCancelled, 10, 0, created)
	store := &fakeRecoveryStore{cutoff: created.Add(time.Second), rows: []repository.RecoveryOrderRecord{
		{Order: order, FillQuantity: "2", FillCount: 1},
		{Order: terminal, FillQuantity: "0"},
	}}
	before := append([]repository.RecoveryOrderRecord(nil), store.rows...)
	summary, err := NewRecoveryService(store, 10).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if summary.ScannedOrders != 1 || summary.ConsistentOrders != 1 || len(summary.Findings) != 0 {
		t.Fatalf("terminal order was not skipped: %+v", summary)
	}
	for i := range before {
		if store.rows[i].Order.Status != before[i].Order.Status ||
			store.rows[i].Order.Version != before[i].Order.Version ||
			store.rows[i].Order.FilledQuantity != before[i].Order.FilledQuantity {
			t.Fatalf("recovery modified fake order at index %d", i)
		}
	}
}

func TestClassifyRecoveryRecordReportsStatusAndQuantityViolations(t *testing.T) {
	created := time.Now().UTC()
	tests := []struct {
		name  string
		order model.Order
		fills string
		count int64
		want  RecoveryInconsistency
	}{
		{
			name:  "pending order unexpectedly has fills",
			order: recoveryOrder("pending-fill", model.OrderStatusPending, 5, 1, created),
			fills: "1", count: 1, want: RecoveryNonExecutableOrderHasFills,
		},
		{
			name:  "active order is fully filled",
			order: recoveryOrder("active-full", model.OrderStatusOpen, 5, 5, created),
			fills: "5", count: 1, want: RecoveryActiveOrderFullyFilled,
		},
		{
			name:  "partial status with zero quantity",
			order: recoveryOrder("partial-zero", model.OrderStatusPartiallyFilled, 5, 0, created),
			fills: "0", want: RecoveryPartialQuantityInvalid,
		},
		{
			name:  "unparseable database aggregate",
			order: recoveryOrder("bad-aggregate", model.OrderStatusOpen, 5, 0, created),
			fills: "invalid", want: RecoveryInvalidFillAggregate,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := classifyRecoveryRecord(repository.RecoveryOrderRecord{
				Order: test.order, FillQuantity: test.fills, FillCount: test.count,
			})
			for _, finding := range got {
				if finding == test.want {
					return
				}
			}
			t.Fatalf("classifications = %v, missing %s", got, test.want)
		})
	}
}

func TestRecoveryServiceBoundsFindingSamples(t *testing.T) {
	created := time.Now().UTC()
	store := &fakeRecoveryStore{cutoff: created.Add(time.Second)}
	for i := range maxRecoveryFindingSamples + 2 {
		store.rows = append(store.rows, repository.RecoveryOrderRecord{
			Order:        recoveryOrder(fmt.Sprintf("finding-%d", i), model.OrderStatusOpen, 5, 1, created),
			FillQuantity: "0",
		})
	}
	summary, err := NewRecoveryService(store, repository.MaxRecoveryBatchSize).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if summary.InconsistentOrders != maxRecoveryFindingSamples+2 || len(summary.Findings) != maxRecoveryFindingSamples || !summary.FindingsTruncated {
		t.Fatalf("finding sample was not bounded: inconsistent=%d sample=%d truncated=%t", summary.InconsistentOrders, len(summary.Findings), summary.FindingsTruncated)
	}
}

func recoveryOrder(key string, status model.OrderStatus, quantity, filled int64, createdAt time.Time) model.Order {
	return model.Order{
		ID: uuid.New(), UserID: uuid.New(), IdempotencyKey: key,
		Status: status, Quantity: quantity, FilledQuantity: filled,
		Version: 1, CreatedAt: createdAt,
	}
}

package orderbook

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestCancelOrderRemovesOnlyOrderAtPriceLevel(t *testing.T) {
	book := NewOrderBook()
	target := testMatchingOrder("only-at-price")
	target.PricePaise = 1000
	other := testMatchingOrder("other-price")
	other.PricePaise = 900
	if err := book.AddOrder(target); err != nil {
		t.Fatal(err)
	}
	if err := book.AddOrder(other); err != nil {
		t.Fatal(err)
	}

	cancelled, err := book.CancelOrder(target.ID)
	if err != nil {
		t.Fatalf("CancelOrder() error = %v", err)
	}
	if cancelled.ID != target.ID || cancelled.Quantity != target.Quantity || cancelled.RemainingQty != target.RemainingQty {
		t.Fatalf("cancelled order = %+v", cancelled)
	}
	if book.buyLevels[1000] != nil || book.buyPrices[0] != 900 {
		t.Fatalf("empty price level was not removed: levels=%v prices=%v", book.buyLevels, book.buyPrices)
	}
	if book.buyLevels[900] == nil || book.buyLevels[900].Head.Order.ID != other.ID {
		t.Fatal("cancelling one level changed the remaining price level")
	}
}

func TestCancelOrderHeadMiddleAndTailPreservesFIFO(t *testing.T) {
	tests := []struct {
		name     string
		cancelID string
		wantIDs  []string
	}{
		{name: "head", cancelID: "a", wantIDs: []string{"b", "c"}},
		{name: "middle", cancelID: "b", wantIDs: []string{"a", "c"}},
		{name: "tail", cancelID: "c", wantIDs: []string{"a", "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			book := NewOrderBook()
			for _, id := range []string{"a", "b", "c"} {
				order := testMatchingOrder(id)
				if err := book.AddOrder(order); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := book.CancelOrder(tt.cancelID); err != nil {
				t.Fatalf("CancelOrder() error = %v", err)
			}
			if got := orderIDsAtLevel(book.buyLevels[1250]); !equalStrings(got, tt.wantIDs) {
				t.Fatalf("remaining FIFO IDs = %v, want %v", got, tt.wantIDs)
			}
		})
	}
}

func TestCancelOrderPreservesPartiallyFilledQuantities(t *testing.T) {
	book := NewOrderBook()
	order := testMatchingOrder("partial")
	order.Quantity = 10
	order.RemainingQty = 4
	if err := book.AddOrder(order); err != nil {
		t.Fatal(err)
	}

	cancelled, err := book.CancelOrder(order.ID)
	if err != nil {
		t.Fatalf("CancelOrder() error = %v", err)
	}
	if cancelled.ID != order.ID || cancelled.Quantity != 10 || cancelled.RemainingQty != 4 {
		t.Fatalf("cancelled partially filled order = %+v", cancelled)
	}
	if _, exists := book.ordersByID[order.ID]; exists {
		t.Fatal("cancelled order remains indexed")
	}
	if len(book.buyPrices) != 0 || len(book.buyLevels) != 0 {
		t.Fatal("partially filled order's level was not cleaned up")
	}
}

func TestCancelOrderReturnsNotFoundForMissingID(t *testing.T) {
	book := NewOrderBook()
	if _, err := book.CancelOrder("missing"); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("CancelOrder() error = %v, want ErrOrderNotFound", err)
	}
}

func TestCancelOrderIsSafeForConcurrentCalls(t *testing.T) {
	book := NewOrderBook()
	order := testMatchingOrder("concurrent-cancel")
	if err := book.AddOrder(order); err != nil {
		t.Fatal(err)
	}

	const callers = 24
	results := make(chan error, callers)
	var wait sync.WaitGroup
	wait.Add(callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer wait.Done()
			_, err := book.CancelOrder(order.ID)
			results <- err
		}()
	}
	wait.Wait()
	close(results)

	successes := 0
	for err := range results {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, ErrOrderNotFound) {
			t.Errorf("concurrent CancelOrder() error = %v, want ErrOrderNotFound", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful cancellations = %d, want 1", successes)
	}
	if _, exists := book.ordersByID[order.ID]; exists {
		t.Fatal("order remains indexed after concurrent cancellation")
	}
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestCancelOrderErrorIncludesOrderID(t *testing.T) {
	book := NewOrderBook()
	const missingID = "missing-id"
	_, err := book.CancelOrder(missingID)
	if err == nil || !errors.Is(err, ErrOrderNotFound) || !strings.Contains(err.Error(), missingID) {
		t.Fatalf("CancelOrder() error = %v, want not-found error containing %q", err, missingID)
	}
}

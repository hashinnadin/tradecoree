package orderbook

import (
	"testing"
	"time"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

func TestMatchIncomingOrderMatchesMultipleRestingOrders(t *testing.T) {
	book := NewOrderBook()
	addMatchTestOrder(t, book, "sell-first", matchingmodel.SideSell, 1000, 3)
	addMatchTestOrder(t, book, "sell-second", matchingmodel.SideSell, 1010, 4)
	incoming := testMatchingOrder("incoming-buy")
	incoming.Side = matchingmodel.SideBuy
	incoming.PricePaise = 1050
	incoming.Quantity = 10
	incoming.RemainingQty = 10
	// The incoming timestamp is deliberately earlier; the resting sell prices
	// still determine both executions.
	incoming.CreatedAt = time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)

	results, updated, err := book.MatchIncomingOrder(incoming)
	if err != nil {
		t.Fatalf("MatchIncomingOrder() error = %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("number of executions = %d, want 2", len(results))
	}
	if results[0].SellOrder.ID != "sell-first" || results[0].Quantity != 3 || results[0].ExecutionPricePaise != 1000 {
		t.Fatalf("first execution = %+v", results[0])
	}
	if results[1].SellOrder.ID != "sell-second" || results[1].Quantity != 4 || results[1].ExecutionPricePaise != 1010 {
		t.Fatalf("second execution = %+v", results[1])
	}
	if updated.RemainingQty != 3 || book.buyLevels[1050] == nil || book.buyLevels[1050].Head.Order.ID != incoming.ID {
		t.Fatalf("incoming remainder = %d, orderbook entry = %+v", updated.RemainingQty, book.buyLevels[1050])
	}
	if len(book.sellPrices) != 0 {
		t.Fatalf("fully consumed SELL levels remain: %v", book.sellPrices)
	}
}

func TestMatchIncomingOrderPartiallyFillsRestingOrderAndPreservesFIFO(t *testing.T) {
	book := NewOrderBook()
	addMatchTestOrder(t, book, "sell-first", matchingmodel.SideSell, 1000, 10)
	addMatchTestOrder(t, book, "sell-second", matchingmodel.SideSell, 1000, 5)
	incoming := testMatchingOrder("incoming-buy")
	incoming.Side = matchingmodel.SideBuy
	incoming.PricePaise = 1000
	incoming.Quantity = 4
	incoming.RemainingQty = 4

	results, updated, err := book.MatchIncomingOrder(incoming)
	if err != nil {
		t.Fatalf("MatchIncomingOrder() error = %v", err)
	}
	if len(results) != 1 || results[0].Quantity != 4 || results[0].SellOrder.RemainingQty != 6 {
		t.Fatalf("partial execution = %+v", results)
	}
	if updated.RemainingQty != 0 {
		t.Fatalf("incoming RemainingQty = %d, want 0", updated.RemainingQty)
	}
	level := book.sellLevels[1000]
	if level == nil || level.Head == nil || level.Head.Order.ID != "sell-first" || level.Head.Order.RemainingQty != 6 || level.Head.Next == nil || level.Head.Next.Order.ID != "sell-second" {
		t.Fatalf("resting SELL FIFO changed: %+v", level)
	}
	if _, exists := book.ordersByID[incoming.ID]; exists {
		t.Fatal("fully matched incoming order was added to the book")
	}
}

func TestMatchIncomingOrderAddsUnfilledRemainderAfterExistingFIFO(t *testing.T) {
	book := NewOrderBook()
	addMatchTestOrder(t, book, "resting-buy", matchingmodel.SideBuy, 1000, 3)
	addMatchTestOrder(t, book, "existing-sell", matchingmodel.SideSell, 900, 2)
	incoming := testMatchingOrder("incoming-sell")
	incoming.Side = matchingmodel.SideSell
	incoming.PricePaise = 900
	incoming.Quantity = 7
	incoming.RemainingQty = 7

	results, updated, err := book.MatchIncomingOrder(incoming)
	if err != nil {
		t.Fatalf("MatchIncomingOrder() error = %v", err)
	}
	if len(results) != 1 || results[0].Quantity != 3 || results[0].ExecutionPricePaise != 1000 {
		t.Fatalf("execution = %+v", results)
	}
	if updated.RemainingQty != 4 {
		t.Fatalf("incoming remainder = %d, want 4", updated.RemainingQty)
	}
	level := book.sellLevels[900]
	if level == nil || level.Head == nil || level.Head.Order.ID != "existing-sell" || level.Head.Next == nil || level.Head.Next.Order.ID != incoming.ID || level.Tail != level.Head.Next {
		t.Fatalf("incoming remainder did not append after existing FIFO order: %+v", level)
	}
}

func TestMatchIncomingOrderNoMatch(t *testing.T) {
	book := NewOrderBook()
	addMatchTestOrder(t, book, "resting-sell", matchingmodel.SideSell, 1000, 2)
	incoming := testMatchingOrder("incoming-buy")
	incoming.Side = matchingmodel.SideBuy
	incoming.PricePaise = 900
	incoming.Quantity = 4
	incoming.RemainingQty = 4

	results, updated, err := book.MatchIncomingOrder(incoming)
	if err != nil {
		t.Fatalf("MatchIncomingOrder() error = %v", err)
	}
	if len(results) != 0 || updated.RemainingQty != 4 {
		t.Fatalf("no-match results/remainder = %v/%d", results, updated.RemainingQty)
	}
	if book.buyLevels[900] == nil || book.buyLevels[900].Head.Order.ID != incoming.ID || book.sellLevels[1000].Head.Order.RemainingQty != 2 {
		t.Fatal("non-crossing incoming order was not safely added without changing resting order")
	}
}

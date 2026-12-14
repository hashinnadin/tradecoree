package orderbook

import (
	"testing"
	"time"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

func TestMatchTopFullyFillsBothOrders(t *testing.T) {
	book := NewOrderBook()
	addMatchTestOrder(t, book, "buy", matchingmodel.SideBuy, 1050, 4)
	addMatchTestOrder(t, book, "sell", matchingmodel.SideSell, 1000, 4)

	match, ok := book.MatchTop()
	if !ok {
		t.Fatal("MatchTop() did not match crossing orders")
	}
	if match.Quantity != 4 || match.BuyOrder.ID != "buy" || match.SellOrder.ID != "sell" {
		t.Fatalf("match result = %+v", match)
	}
	if match.BuyOrder.RemainingQty != 0 || match.SellOrder.RemainingQty != 0 {
		t.Fatalf("filled order snapshots = BUY %d, SELL %d", match.BuyOrder.RemainingQty, match.SellOrder.RemainingQty)
	}
	if len(book.ordersByID) != 0 || len(book.buyPrices) != 0 || len(book.sellPrices) != 0 {
		t.Fatal("fully filled orders remain in the order book")
	}
}

func TestMatchTopPartiallyFillsAndPreservesFIFO(t *testing.T) {
	book := NewOrderBook()
	addMatchTestOrder(t, book, "buy-first", matchingmodel.SideBuy, 1000, 10)
	addMatchTestOrder(t, book, "buy-second", matchingmodel.SideBuy, 1000, 3)
	addMatchTestOrder(t, book, "sell", matchingmodel.SideSell, 900, 4)

	match, ok := book.MatchTop()
	if !ok {
		t.Fatal("MatchTop() did not match crossing orders")
	}
	if match.Quantity != 4 || match.BuyOrder.RemainingQty != 6 || match.SellOrder.RemainingQty != 0 {
		t.Fatalf("partial match result = %+v", match)
	}
	level := book.buyLevels[1000]
	if level == nil || level.Head == nil || level.Head.Order.ID != "buy-first" || level.Head.Order.RemainingQty != 6 || level.Head.Next == nil || level.Head.Next.Order.ID != "buy-second" {
		t.Fatalf("partially filled BUY did not preserve FIFO position: %+v", level)
	}
	if _, exists := book.ordersByID["sell"]; exists {
		t.Fatal("fully filled SELL order remains indexed")
	}
}

func TestMatchTopReturnsNoMatchWhenPricesDoNotCross(t *testing.T) {
	book := NewOrderBook()
	addMatchTestOrder(t, book, "buy", matchingmodel.SideBuy, 999, 2)
	addMatchTestOrder(t, book, "sell", matchingmodel.SideSell, 1000, 2)

	if match, ok := book.MatchTop(); ok {
		t.Fatalf("MatchTop() = %+v, true; want no match", match)
	}
	if book.buyLevels[999].Head.Order.RemainingQty != 2 || book.sellLevels[1000].Head.Order.RemainingQty != 2 || len(book.ordersByID) != 2 {
		t.Fatal("non-crossing orders were changed")
	}
}

func TestMatchTopReturnsNoMatchWhenEitherSideIsEmpty(t *testing.T) {
	tests := []struct {
		name string
		side matchingmodel.Side
	}{
		{name: "both sides empty"},
		{name: "BUY only", side: matchingmodel.SideBuy},
		{name: "SELL only", side: matchingmodel.SideSell},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			book := NewOrderBook()
			if tt.side != "" {
				addMatchTestOrder(t, book, "only", tt.side, 1000, 2)
			}
			if match, ok := book.MatchTop(); ok {
				t.Fatalf("MatchTop() = %+v, true; want no match", match)
			}
		})
	}
}

func TestMatchTopUsesRestingOrderPrice(t *testing.T) {
	earlier := time.Date(2026, time.December, 14, 10, 0, 0, 0, time.UTC)
	later := earlier.Add(time.Second)
	tests := []struct {
		name               string
		buyPrice           int64
		sellPrice          int64
		buyCreatedAt       time.Time
		sellCreatedAt      time.Time
		wantExecutionPrice int64
	}{
		{name: "resting BUY", buyPrice: 1050, sellPrice: 1000, buyCreatedAt: earlier, sellCreatedAt: later, wantExecutionPrice: 1050},
		{name: "resting SELL", buyPrice: 1050, sellPrice: 1000, buyCreatedAt: later, sellCreatedAt: earlier, wantExecutionPrice: 1000},
		{name: "equal prices", buyPrice: 1000, sellPrice: 1000, buyCreatedAt: earlier, sellCreatedAt: later, wantExecutionPrice: 1000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			book := NewOrderBook()
			addTimedMatchTestOrder(t, book, "buy", matchingmodel.SideBuy, tt.buyPrice, 2, tt.buyCreatedAt)
			addTimedMatchTestOrder(t, book, "sell", matchingmodel.SideSell, tt.sellPrice, 2, tt.sellCreatedAt)
			match, ok := book.MatchTop()
			if !ok {
				t.Fatal("MatchTop() did not match crossing orders")
			}
			if match.ExecutionPricePaise != tt.wantExecutionPrice {
				t.Fatalf("execution price = %d, want %d", match.ExecutionPricePaise, tt.wantExecutionPrice)
			}
		})
	}
}

func addMatchTestOrder(t *testing.T, book *OrderBook, id string, side matchingmodel.Side, price, quantity int64) {
	t.Helper()
	order := testMatchingOrder(id)
	addTimedMatchTestOrder(t, book, id, side, price, quantity, order.CreatedAt)
}

func addTimedMatchTestOrder(t *testing.T, book *OrderBook, id string, side matchingmodel.Side, price, quantity int64, createdAt time.Time) {
	t.Helper()
	order := testMatchingOrder(id)
	order.Side = side
	order.PricePaise = price
	order.Quantity = quantity
	order.RemainingQty = quantity
	order.CreatedAt = createdAt
	if err := book.AddOrder(order); err != nil {
		t.Fatalf("AddOrder(%s) error = %v", id, err)
	}
}

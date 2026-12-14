package orderbook

import (
	"errors"
	"reflect"
	"testing"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

func TestAddOrderCreatesAndReusesPriceLevelsBySide(t *testing.T) {
	tests := []struct {
		name       string
		side       matchingmodel.Side
		newPrice   int64
		wantPrices []int64
		levels     func(*OrderBook) map[int64]*PriceLevel
		prices     func(*OrderBook) []int64
	}{
		{
			name: "BUY", side: matchingmodel.SideBuy, newPrice: 900,
			wantPrices: []int64{1000, 900},
			levels:     func(book *OrderBook) map[int64]*PriceLevel { return book.buyLevels },
			prices:     func(book *OrderBook) []int64 { return book.buyPrices },
		},
		{
			name: "SELL", side: matchingmodel.SideSell, newPrice: 1100,
			wantPrices: []int64{1000, 1100},
			levels:     func(book *OrderBook) map[int64]*PriceLevel { return book.sellLevels },
			prices:     func(book *OrderBook) []int64 { return book.sellPrices },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			book := NewOrderBook()
			firstOrder := testMatchingOrder("first")
			firstOrder.Side, firstOrder.PricePaise = tt.side, 1000
			if err := book.AddOrder(firstOrder); err != nil {
				t.Fatalf("AddOrder(first) error = %v", err)
			}
			firstLevel := tt.levels(book)[1000]
			if firstLevel == nil || firstLevel.Price != 1000 {
				t.Fatalf("new level = %+v", firstLevel)
			}

			secondOrder := testMatchingOrder("second")
			secondOrder.Side, secondOrder.PricePaise = tt.side, 1000
			if err := book.AddOrder(secondOrder); err != nil {
				t.Fatalf("AddOrder(second) error = %v", err)
			}
			if tt.levels(book)[1000] != firstLevel {
				t.Fatal("same-price order did not reuse its level")
			}
			if firstLevel.Head.Order.ID != "first" || firstLevel.Tail.Order.ID != "second" || firstLevel.Head.Next != firstLevel.Tail || firstLevel.Tail.Prev != firstLevel.Head {
				t.Fatalf("same-price orders are not FIFO: head=%+v tail=%+v", firstLevel.Head, firstLevel.Tail)
			}

			newOrder := testMatchingOrder("new-price")
			newOrder.Side, newOrder.PricePaise = tt.side, tt.newPrice
			if err := book.AddOrder(newOrder); err != nil {
				t.Fatalf("AddOrder(new price) error = %v", err)
			}
			if tt.levels(book)[tt.newPrice] == nil {
				t.Fatal("new price level was not created")
			}
			if got := tt.prices(book); !reflect.DeepEqual(got, tt.wantPrices) {
				t.Fatalf("price index = %v, want %v", got, tt.wantPrices)
			}
		})
	}
}

func TestAddOrderRejectsDuplicateID(t *testing.T) {
	book := NewOrderBook()
	order := testMatchingOrder("duplicate")
	if err := book.AddOrder(order); err != nil {
		t.Fatalf("AddOrder(first) error = %v", err)
	}

	duplicate := order
	duplicate.Side = matchingmodel.SideSell
	duplicate.PricePaise++
	if err := book.AddOrder(duplicate); !errors.Is(err, ErrDuplicateOrderID) {
		t.Fatalf("AddOrder(duplicate) error = %v, want ErrDuplicateOrderID", err)
	}
	if len(book.ordersByID) != 1 || len(book.sellLevels) != 0 || len(book.buyLevels) != 1 {
		t.Fatal("duplicate order changed order book indexes")
	}
}

func TestAddOrderRejectsInvalidOrders(t *testing.T) {
	book := NewOrderBook()
	invalid := testMatchingOrder("")
	if err := book.AddOrder(invalid); err == nil {
		t.Fatal("AddOrder() accepted an invalid order")
	}
	if len(book.ordersByID) != 0 || len(book.buyLevels) != 0 || len(book.sellLevels) != 0 {
		t.Fatal("invalid order changed order book indexes")
	}

	fullyConsumed := testMatchingOrder("fully-consumed")
	fullyConsumed.RemainingQty = 0
	if err := book.AddOrder(fullyConsumed); !errors.Is(err, ErrOrderFullyConsumed) {
		t.Fatalf("AddOrder(fully consumed) error = %v, want ErrOrderFullyConsumed", err)
	}
	if len(book.ordersByID) != 0 {
		t.Fatal("fully consumed order was added")
	}
}

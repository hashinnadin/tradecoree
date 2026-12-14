package orderbook

import (
	"reflect"
	"testing"
	"time"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

func TestNewOrderBookInitializesIndexes(t *testing.T) {
	book := NewOrderBook()
	if book == nil {
		t.Fatal("NewOrderBook() returned nil")
	}
	if book.buyLevels == nil || book.sellLevels == nil || book.ordersByID == nil {
		t.Fatal("NewOrderBook() did not initialize all maps")
	}
	if book.buyPrices == nil || book.sellPrices == nil {
		t.Fatal("NewOrderBook() did not initialize price slices")
	}
}

func TestAppendOrderSetsFirstNodeAsHeadAndTail(t *testing.T) {
	book := NewOrderBook()
	level := &PriceLevel{Price: 1250}
	order := testMatchingOrder("first")

	node := book.appendOrder(level, order)
	if level.Head != node || level.Tail != node {
		t.Fatal("first appended node should be both head and tail")
	}
	if node.Order.ID != order.ID || node.Level != level || node.Prev != nil || node.Next != nil {
		t.Fatalf("unexpected first node links: %+v", node)
	}
	if book.ordersByID[order.ID] != node {
		t.Fatal("first appended node was not indexed by order ID")
	}
}

func TestAppendOrderPreservesFIFO(t *testing.T) {
	book := NewOrderBook()
	level := &PriceLevel{Price: 1250}
	first := book.appendOrder(level, testMatchingOrder("first"))
	second := book.appendOrder(level, testMatchingOrder("second"))
	third := book.appendOrder(level, testMatchingOrder("third"))

	if level.Head != first || level.Tail != third {
		t.Fatal("head and tail do not match insertion order")
	}
	if first.Prev != nil || first.Next != second || second.Prev != first || second.Next != third || third.Prev != second || third.Next != nil {
		t.Fatal("linked-list pointers do not preserve FIFO order")
	}
	if book.ordersByID[first.Order.ID] != first || book.ordersByID[second.Order.ID] != second || book.ordersByID[third.Order.ID] != third {
		t.Fatal("appended nodes are missing from order ID index")
	}
}

func TestInsertBuyPriceSortsDescendingAndDeduplicates(t *testing.T) {
	book := NewOrderBook()
	for _, price := range []int64{1010, 990, 1050, 1010, 1000} {
		book.insertBuyPrice(price)
	}
	want := []int64{1050, 1010, 1000, 990}
	if !reflect.DeepEqual(book.buyPrices, want) {
		t.Fatalf("buy prices = %v, want %v", book.buyPrices, want)
	}
}

func TestInsertSellPriceSortsAscendingAndDeduplicates(t *testing.T) {
	book := NewOrderBook()
	for _, price := range []int64{1010, 990, 1050, 1010, 1000} {
		book.insertSellPrice(price)
	}
	want := []int64{990, 1000, 1010, 1050}
	if !reflect.DeepEqual(book.sellPrices, want) {
		t.Fatalf("sell prices = %v, want %v", book.sellPrices, want)
	}
}

func testMatchingOrder(id string) matchingmodel.Order {
	return matchingmodel.Order{
		ID: id, Symbol: "INFY", Side: matchingmodel.SideBuy,
		PricePaise: 1250, Quantity: 4, RemainingQty: 4,
		CreatedAt: time.Date(2026, time.December, 13, 10, 0, 0, 0, time.UTC),
	}
}

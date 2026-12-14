package orderbook

import (
	"reflect"
	"testing"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

func TestGetSnapshotReturnsEmptySidesForEmptyBook(t *testing.T) {
	snapshot := NewOrderBook().GetSnapshot()
	if len(snapshot.BuyOrders) != 0 || len(snapshot.SellOrders) != 0 {
		t.Fatalf("empty book snapshot = %+v", snapshot)
	}
}

func TestGetSnapshotPreservesPricePriorityAndFIFO(t *testing.T) {
	book := NewOrderBook()
	addSnapshotTestOrder(t, book, "buy-low", matchingmodel.SideBuy, 900, 5, 5)
	addSnapshotTestOrder(t, book, "buy-high-first", matchingmodel.SideBuy, 1100, 8, 8)
	addSnapshotTestOrder(t, book, "buy-high-second", matchingmodel.SideBuy, 1100, 3, 3)
	addSnapshotTestOrder(t, book, "sell-high", matchingmodel.SideSell, 1200, 2, 2)
	addSnapshotTestOrder(t, book, "sell-low-first", matchingmodel.SideSell, 1000, 6, 6)
	addSnapshotTestOrder(t, book, "sell-low-second", matchingmodel.SideSell, 1000, 4, 4)

	snapshot := book.GetSnapshot()
	wantBuys := []string{"buy-high-first", "buy-high-second", "buy-low"}
	wantSells := []string{"sell-low-first", "sell-low-second", "sell-high"}
	if got := snapshotOrderIDs(snapshot.BuyOrders); !reflect.DeepEqual(got, wantBuys) {
		t.Fatalf("BUY snapshot IDs = %v, want %v", got, wantBuys)
	}
	if got := snapshotOrderIDs(snapshot.SellOrders); !reflect.DeepEqual(got, wantSells) {
		t.Fatalf("SELL snapshot IDs = %v, want %v", got, wantSells)
	}
}

func TestGetSnapshotIncludesPartialFillQuantities(t *testing.T) {
	book := NewOrderBook()
	addSnapshotTestOrder(t, book, "partial-buy", matchingmodel.SideBuy, 1250, 10, 4)

	snapshot := book.GetSnapshot()
	if len(snapshot.BuyOrders) != 1 {
		t.Fatalf("BUY snapshot length = %d, want 1", len(snapshot.BuyOrders))
	}
	order := snapshot.BuyOrders[0]
	if order.ID != "partial-buy" || order.PricePaise != 1250 || order.Quantity != 10 || order.RemainingQty != 4 {
		t.Fatalf("partial order snapshot = %+v", order)
	}
}

func TestGetSnapshotOrdersAreIndependentCopies(t *testing.T) {
	book := NewOrderBook()
	addSnapshotTestOrder(t, book, "copy-buy", matchingmodel.SideBuy, 1250, 10, 7)
	addSnapshotTestOrder(t, book, "copy-sell", matchingmodel.SideSell, 1300, 8, 5)

	snapshot := book.GetSnapshot()
	snapshot.BuyOrders[0].ID = "changed"
	snapshot.BuyOrders[0].RemainingQty = 0
	snapshot.SellOrders[0].PricePaise = 1
	snapshot.SellOrders = nil

	actual := book.GetSnapshot()
	if len(actual.BuyOrders) != 1 || actual.BuyOrders[0].ID != "copy-buy" || actual.BuyOrders[0].RemainingQty != 7 {
		t.Fatalf("BUY book changed through snapshot: %+v", actual.BuyOrders)
	}
	if len(actual.SellOrders) != 1 || actual.SellOrders[0].ID != "copy-sell" || actual.SellOrders[0].PricePaise != 1300 {
		t.Fatalf("SELL book changed through snapshot: %+v", actual.SellOrders)
	}
}

func addSnapshotTestOrder(t *testing.T, book *OrderBook, id string, side matchingmodel.Side, price, quantity, remaining int64) {
	t.Helper()
	order := testMatchingOrder(id)
	order.Side = side
	order.PricePaise = price
	order.Quantity = quantity
	order.RemainingQty = remaining
	if err := book.AddOrder(order); err != nil {
		t.Fatalf("AddOrder(%s) error = %v", id, err)
	}
}

func snapshotOrderIDs(orders []matchingmodel.Order) []string {
	ids := make([]string, 0, len(orders))
	for _, order := range orders {
		ids = append(ids, order.ID)
	}
	return ids
}

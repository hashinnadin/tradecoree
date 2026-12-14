package orderbook

import (
	"errors"
	"reflect"
	"testing"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

func TestRemoveOrderMaintainsFIFOForHeadTailAndMiddle(t *testing.T) {
	tests := []struct {
		name     string
		removeID string
		wantIDs  []string
	}{
		{name: "head", removeID: "a", wantIDs: []string{"b", "c", "d"}},
		{name: "tail", removeID: "d", wantIDs: []string{"a", "b", "c"}},
		{name: "middle", removeID: "b", wantIDs: []string{"a", "c", "d"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			book := NewOrderBook()
			for _, id := range []string{"a", "b", "c", "d"} {
				order := testMatchingOrder(id)
				if err := book.AddOrder(order); err != nil {
					t.Fatalf("AddOrder(%s) error = %v", id, err)
				}
			}
			removed := book.ordersByID[tt.removeID]
			if err := book.RemoveOrder(tt.removeID); err != nil {
				t.Fatalf("RemoveOrder() error = %v", err)
			}
			if _, exists := book.ordersByID[tt.removeID]; exists {
				t.Fatal("removed ID remains indexed")
			}
			if removed.Prev != nil || removed.Next != nil || removed.Level != nil {
				t.Fatal("removed node was not detached")
			}
			if got := orderIDsAtLevel(book.buyLevels[1250]); !reflect.DeepEqual(got, tt.wantIDs) {
				t.Fatalf("remaining FIFO IDs = %v, want %v", got, tt.wantIDs)
			}
		})
	}
}

func TestRemoveOrderRemovesOnlyNodeAndEmptyPriceLevel(t *testing.T) {
	for _, side := range []matchingmodel.Side{matchingmodel.SideBuy, matchingmodel.SideSell} {
		t.Run(string(side), func(t *testing.T) {
			book := NewOrderBook()
			removed := testMatchingOrder("removed-" + string(side))
			removed.Side, removed.PricePaise = side, 1000
			other := testMatchingOrder("other-" + string(side))
			other.Side, other.PricePaise = side, 900
			if err := book.AddOrder(removed); err != nil {
				t.Fatal(err)
			}
			if err := book.AddOrder(other); err != nil {
				t.Fatal(err)
			}

			if err := book.RemoveOrder(removed.ID); err != nil {
				t.Fatalf("RemoveOrder(only node) error = %v", err)
			}
			if book.ordersByID[removed.ID] != nil {
				t.Fatal("removed order remains in ID index")
			}
			if side == matchingmodel.SideBuy {
				if book.buyLevels[1000] != nil || !reflect.DeepEqual(book.buyPrices, []int64{900}) {
					t.Fatalf("BUY level/index after cleanup: %v / %v", book.buyLevels, book.buyPrices)
				}
				if book.buyLevels[900] == nil {
					t.Fatal("removing one level removed a different BUY level")
				}
			} else {
				if book.sellLevels[1000] != nil || !reflect.DeepEqual(book.sellPrices, []int64{900}) {
					t.Fatalf("SELL level/index after cleanup: %v / %v", book.sellLevels, book.sellPrices)
				}
				if book.sellLevels[900] == nil {
					t.Fatal("removing one level removed a different SELL level")
				}
			}
		})
	}
}

func TestRemoveOrderMissingID(t *testing.T) {
	book := NewOrderBook()
	if err := book.RemoveOrder("missing"); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("RemoveOrder() error = %v, want ErrOrderNotFound", err)
	}
	if len(book.ordersByID) != 0 || len(book.buyLevels) != 0 || len(book.sellLevels) != 0 {
		t.Fatal("missing ID changed order book")
	}
}

func orderIDsAtLevel(level *PriceLevel) []string {
	ids := make([]string, 0)
	for node := level.Head; node != nil; node = node.Next {
		ids = append(ids, node.Order.ID)
	}
	return ids
}

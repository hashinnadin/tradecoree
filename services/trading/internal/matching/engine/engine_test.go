package engine

import (
	"errors"
	"sync"
	"testing"
	"time"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/matching/orderbook"
)

func TestNewEngineInitializesOrderBookRegistry(t *testing.T) {
	engine := NewEngine()
	if engine == nil {
		t.Fatal("NewEngine() returned nil")
	}
	if engine.books == nil {
		t.Fatal("NewEngine() did not initialize books map")
	}
	if len(engine.books) != 0 {
		t.Fatalf("NewEngine() initialized %d books, want 0", len(engine.books))
	}
}

func TestGetOrCreateOrderBookCreatesBook(t *testing.T) {
	engine := NewEngine()
	book, err := engine.GetOrCreateOrderBook(" infy ")
	if err != nil {
		t.Fatalf("GetOrCreateOrderBook() error = %v", err)
	}
	if book == nil {
		t.Fatal("GetOrCreateOrderBook() returned nil book")
	}
	if engine.books["INFY"] != book {
		t.Fatal("created book was not stored under normalized symbol")
	}
}

func TestGetOrCreateOrderBookReturnsExistingBook(t *testing.T) {
	engine := NewEngine()
	first, err := engine.GetOrCreateOrderBook("INFY")
	if err != nil {
		t.Fatal(err)
	}
	second, err := engine.GetOrCreateOrderBook(" infy ")
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Fatal("normalized existing symbol returned a different OrderBook")
	}
}

func TestGetOrCreateOrderBookSeparatesSymbols(t *testing.T) {
	engine := NewEngine()
	infy, err := engine.GetOrCreateOrderBook("INFY")
	if err != nil {
		t.Fatal(err)
	}
	tcs, err := engine.GetOrCreateOrderBook("TCS")
	if err != nil {
		t.Fatal(err)
	}
	if infy == tcs {
		t.Fatal("different symbols share the same OrderBook")
	}
}

func TestGetOrCreateOrderBookRejectsEmptySymbol(t *testing.T) {
	engine := NewEngine()
	for _, symbol := range []string{"", " \t\n "} {
		if book, err := engine.GetOrCreateOrderBook(symbol); err != ErrInvalidSymbol {
			t.Fatalf("GetOrCreateOrderBook(%q) = %v, %v; want nil, ErrInvalidSymbol", symbol, book, err)
		}
	}
	if len(engine.books) != 0 {
		t.Fatal("invalid symbol created an order book")
	}
}

func TestGetOrderBookReturnsExistingBookWithNormalizedSymbol(t *testing.T) {
	engine := NewEngine()
	want, err := engine.GetOrCreateOrderBook("INFY")
	if err != nil {
		t.Fatal(err)
	}

	got, err := engine.GetOrderBook(" infy ")
	if err != nil {
		t.Fatalf("GetOrderBook() error = %v", err)
	}
	if got != want {
		t.Fatal("GetOrderBook() returned a different OrderBook")
	}
}

func TestGetOrderBookRejectsMissingBookWithoutCreatingIt(t *testing.T) {
	engine := NewEngine()
	if book, err := engine.GetOrderBook("UNKNOWN"); book != nil || !errors.Is(err, ErrOrderBookNotFound) {
		t.Fatalf("GetOrderBook() = %v, %v; want nil, ErrOrderBookNotFound", book, err)
	}
	if len(engine.books) != 0 {
		t.Fatal("GetOrderBook() created a book for an unknown symbol")
	}
}

func TestGetOrderBookSupportsConcurrentReads(t *testing.T) {
	engine := NewEngine()
	want, err := engine.GetOrCreateOrderBook("INFY")
	if err != nil {
		t.Fatal(err)
	}

	const readers = 20
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := engine.GetOrderBook(" infy ")
			if err != nil {
				t.Errorf("GetOrderBook() error = %v", err)
				return
			}
			if got != want {
				t.Errorf("GetOrderBook() returned %p, want %p", got, want)
			}
		}()
	}
	wg.Wait()
}

func TestGetSnapshotReturnsExistingBookSnapshot(t *testing.T) {
	engine := NewEngine()
	buy := validEngineOrder("buy-1", "INFY")
	sell := validEngineOrder("sell-1", "INFY")
	sell.Side, sell.PricePaise = matchingmodel.SideSell, 1300
	if err := engine.AddOrderToBook(buy); err != nil {
		t.Fatal(err)
	}
	if err := engine.AddOrderToBook(sell); err != nil {
		t.Fatal(err)
	}

	snapshot, err := engine.GetSnapshot("INFY")
	if err != nil {
		t.Fatalf("GetSnapshot() error = %v", err)
	}
	if len(snapshot.BuyOrders) != 1 || snapshot.BuyOrders[0].ID != buy.ID {
		t.Fatalf("BUY snapshot = %+v", snapshot.BuyOrders)
	}
	if len(snapshot.SellOrders) != 1 || snapshot.SellOrders[0].ID != sell.ID {
		t.Fatalf("SELL snapshot = %+v", snapshot.SellOrders)
	}
}

func TestGetSnapshotRejectsMissingBookWithoutCreatingIt(t *testing.T) {
	engine := NewEngine()
	snapshot, err := engine.GetSnapshot("UNKNOWN")
	if !errors.Is(err, ErrOrderBookNotFound) {
		t.Fatalf("GetSnapshot() error = %v; want ErrOrderBookNotFound", err)
	}
	if len(snapshot.BuyOrders) != 0 || len(snapshot.SellOrders) != 0 {
		t.Fatalf("missing book snapshot = %+v; want empty", snapshot)
	}
	if len(engine.books) != 0 {
		t.Fatal("GetSnapshot() created a book for an unknown symbol")
	}
}

func TestGetSnapshotNormalizesSymbol(t *testing.T) {
	engine := NewEngine()
	order := validEngineOrder("buy-1", "INFY")
	if err := engine.AddOrderToBook(order); err != nil {
		t.Fatal(err)
	}

	snapshot, err := engine.GetSnapshot(" infy ")
	if err != nil {
		t.Fatalf("GetSnapshot() error = %v", err)
	}
	if len(snapshot.BuyOrders) != 1 || snapshot.BuyOrders[0].ID != order.ID {
		t.Fatalf("normalized symbol snapshot = %+v", snapshot)
	}
}

func TestGetSnapshotIsIndependentOfOrderBook(t *testing.T) {
	engine := NewEngine()
	order := validEngineOrder("buy-1", "INFY")
	if err := engine.AddOrderToBook(order); err != nil {
		t.Fatal(err)
	}

	snapshot, err := engine.GetSnapshot("INFY")
	if err != nil {
		t.Fatal(err)
	}
	snapshot.BuyOrders[0].ID = "mutated"
	snapshot.BuyOrders = append(snapshot.BuyOrders, validEngineOrder("extra", "INFY"))

	actual, err := engine.GetSnapshot("INFY")
	if err != nil {
		t.Fatal(err)
	}
	if len(actual.BuyOrders) != 1 || actual.BuyOrders[0].ID != order.ID {
		t.Fatalf("book changed through returned snapshot: %+v", actual.BuyOrders)
	}
}

func TestAddOrderToBookRoutesAndNormalizesSymbol(t *testing.T) {
	engine := NewEngine()
	order := validEngineOrder("order-1", " infy ")
	if err := engine.AddOrderToBook(order); err != nil {
		t.Fatalf("AddOrderToBook() error = %v", err)
	}
	book := engine.books["INFY"]
	if book == nil {
		t.Fatal("order was not routed to normalized INFY book")
	}
	stored, err := book.GetBestBuy()
	if err != nil || stored.ID != order.ID || stored.Symbol != "INFY" {
		t.Fatalf("stored order = %+v, err %v; want normalized symbol INFY", stored, err)
	}
}

func TestAddOrderToBookSeparatesSymbols(t *testing.T) {
	engine := NewEngine()
	first := validEngineOrder("order-1", "INFY")
	second := validEngineOrder("order-2", "TCS")
	if err := engine.AddOrderToBook(first); err != nil {
		t.Fatal(err)
	}
	if err := engine.AddOrderToBook(second); err != nil {
		t.Fatal(err)
	}
	if engine.books["INFY"] == nil || engine.books["TCS"] == nil || engine.books["INFY"] == engine.books["TCS"] {
		t.Fatal("orders for different symbols did not get separate books")
	}
	infyBest, infyErr := engine.books["INFY"].GetBestBuy()
	tcsBest, tcsErr := engine.books["TCS"].GetBestBuy()
	if infyErr != nil || tcsErr != nil || infyBest.ID != first.ID || tcsBest.ID != second.ID {
		t.Fatalf("orders were not routed by symbol: INFY=%+v (%v), TCS=%+v (%v)", infyBest, infyErr, tcsBest, tcsErr)
	}
}

func TestAddOrderToBookRejectsInvalidOrder(t *testing.T) {
	engine := NewEngine()
	order := validEngineOrder("", "INFY")
	if err := engine.AddOrderToBook(order); err == nil {
		t.Fatal("AddOrderToBook() accepted an invalid order")
	}
	if len(engine.books) != 0 {
		t.Fatal("invalid order created a book")
	}
}

func TestAddOrderToBookRejectsDuplicateID(t *testing.T) {
	engine := NewEngine()
	order := validEngineOrder("duplicate", "INFY")
	if err := engine.AddOrderToBook(order); err != nil {
		t.Fatalf("first AddOrderToBook() error = %v", err)
	}
	if err := engine.AddOrderToBook(order); !errors.Is(err, orderbook.ErrDuplicateOrderID) {
		t.Fatalf("duplicate AddOrderToBook() error = %v, want ErrDuplicateOrderID", err)
	}
	stored, err := engine.books["INFY"].GetBestBuy()
	if err != nil || stored.ID != order.ID {
		t.Fatalf("order book changed after duplicate: %+v, err %v", stored, err)
	}
}

func TestMatchIncomingOrderMatchesBuyAgainstSell(t *testing.T) {
	engine := NewEngine()
	sell := validEngineOrder("sell-1", "INFY")
	sell.Side, sell.PricePaise, sell.Quantity, sell.RemainingQty = matchingmodel.SideSell, 100, 2, 2
	if err := engine.AddOrderToBook(sell); err != nil {
		t.Fatal(err)
	}

	buy := validEngineOrder("buy-1", " infy ")
	buy.PricePaise, buy.Quantity, buy.RemainingQty = 110, 2, 2
	results, updated, err := engine.MatchIncomingOrder(buy)
	if err != nil {
		t.Fatalf("MatchIncomingOrder() error = %v", err)
	}
	if len(results) != 1 || results[0].BuyOrder.ID != buy.ID || results[0].SellOrder.ID != sell.ID || results[0].Quantity != 2 {
		t.Fatalf("match results = %+v", results)
	}
	if updated.RemainingQty != 0 || updated.Symbol != "INFY" {
		t.Fatalf("updated incoming order = %+v; want filled order with normalized symbol", updated)
	}
}

func TestMatchIncomingOrderMatchesSellAgainstBuy(t *testing.T) {
	engine := NewEngine()
	buy := validEngineOrder("buy-1", "INFY")
	buy.PricePaise = 110
	if err := engine.AddOrderToBook(buy); err != nil {
		t.Fatal(err)
	}

	sell := validEngineOrder("sell-1", "INFY")
	sell.Side, sell.PricePaise = matchingmodel.SideSell, 100
	results, updated, err := engine.MatchIncomingOrder(sell)
	if err != nil {
		t.Fatalf("MatchIncomingOrder() error = %v", err)
	}
	if len(results) != 1 || results[0].BuyOrder.ID != buy.ID || results[0].SellOrder.ID != sell.ID {
		t.Fatalf("match results = %+v", results)
	}
	if updated.RemainingQty != 0 {
		t.Fatalf("updated incoming remaining quantity = %d; want 0", updated.RemainingQty)
	}
}

func TestMatchIncomingOrderSupportsMultipleFills(t *testing.T) {
	engine := NewEngine()
	for _, resting := range []matchingmodel.Order{
		{ID: "sell-1", Symbol: "INFY", Side: matchingmodel.SideSell, PricePaise: 100, Quantity: 2, RemainingQty: 2, CreatedAt: time.Now()},
		{ID: "sell-2", Symbol: "INFY", Side: matchingmodel.SideSell, PricePaise: 105, Quantity: 3, RemainingQty: 3, CreatedAt: time.Now()},
	} {
		if err := engine.AddOrderToBook(resting); err != nil {
			t.Fatal(err)
		}
	}
	incoming := validEngineOrder("buy-1", "INFY")
	incoming.PricePaise, incoming.Quantity, incoming.RemainingQty = 110, 5, 5
	results, updated, err := engine.MatchIncomingOrder(incoming)
	if err != nil {
		t.Fatalf("MatchIncomingOrder() error = %v", err)
	}
	if len(results) != 2 || results[0].SellOrder.ID != "sell-1" || results[1].SellOrder.ID != "sell-2" {
		t.Fatalf("match results = %+v; want fills against sell-1 then sell-2", results)
	}
	if updated.RemainingQty != 0 {
		t.Fatalf("updated incoming remaining quantity = %d; want 0", updated.RemainingQty)
	}
}

func TestMatchIncomingOrderAddsPartialRemainderToBook(t *testing.T) {
	engine := NewEngine()
	sell := validEngineOrder("sell-1", "INFY")
	sell.Side, sell.PricePaise, sell.Quantity, sell.RemainingQty = matchingmodel.SideSell, 100, 2, 2
	if err := engine.AddOrderToBook(sell); err != nil {
		t.Fatal(err)
	}
	incoming := validEngineOrder("buy-1", "INFY")
	incoming.PricePaise, incoming.Quantity, incoming.RemainingQty = 110, 5, 5
	results, updated, err := engine.MatchIncomingOrder(incoming)
	if err != nil {
		t.Fatalf("MatchIncomingOrder() error = %v", err)
	}
	if len(results) != 1 || updated.RemainingQty != 3 {
		t.Fatalf("results=%+v updated=%+v; want one fill and remainder 3", results, updated)
	}
	best, err := engine.books["INFY"].GetBestBuy()
	if err != nil || best.ID != incoming.ID || best.RemainingQty != 3 {
		t.Fatalf("book best BUY = %+v, err=%v; want incoming remainder", best, err)
	}
}

func TestMatchIncomingOrderKeepsSymbolsSeparate(t *testing.T) {
	engine := NewEngine()
	sell := validEngineOrder("sell-1", "INFY")
	sell.Side, sell.PricePaise = matchingmodel.SideSell, 100
	if err := engine.AddOrderToBook(sell); err != nil {
		t.Fatal(err)
	}
	buy := validEngineOrder("buy-1", "TCS")
	buy.PricePaise = 110
	results, updated, err := engine.MatchIncomingOrder(buy)
	if err != nil {
		t.Fatalf("MatchIncomingOrder() error = %v", err)
	}
	if len(results) != 0 || updated.RemainingQty != buy.Quantity {
		t.Fatalf("results=%+v updated=%+v; different symbols must not match", results, updated)
	}
	if _, err := engine.books["INFY"].GetBestSell(); err != nil {
		t.Fatalf("INFY resting order was changed: %v", err)
	}
	if best, err := engine.books["TCS"].GetBestBuy(); err != nil || best.ID != buy.ID {
		t.Fatalf("TCS incoming order = %+v, err=%v", best, err)
	}
}

func TestCancelOrderReturnsCancelledOrder(t *testing.T) {
	engine := NewEngine()
	order := validEngineOrder("order-1", "INFY")
	if err := engine.AddOrderToBook(order); err != nil {
		t.Fatal(err)
	}

	cancelled, err := engine.CancelOrder(" infy ", order.ID)
	if err != nil {
		t.Fatalf("CancelOrder() error = %v", err)
	}
	if cancelled.ID != order.ID || cancelled.Quantity != order.Quantity || cancelled.RemainingQty != order.RemainingQty {
		t.Fatalf("cancelled order = %+v; want original order details", cancelled)
	}
	if _, err := engine.books["INFY"].GetBestBuy(); !errors.Is(err, orderbook.ErrOrderBookEmpty) {
		t.Fatalf("book after cancellation error = %v; want empty book", err)
	}
}

func TestCancelOrderPreservesPartiallyFilledOrderDetails(t *testing.T) {
	engine := NewEngine()
	order := validEngineOrder("partial-1", "INFY")
	order.Quantity, order.RemainingQty = 10, 4
	if err := engine.AddOrderToBook(order); err != nil {
		t.Fatal(err)
	}

	cancelled, err := engine.CancelOrder("INFY", order.ID)
	if err != nil {
		t.Fatalf("CancelOrder() error = %v", err)
	}
	if cancelled.ID != order.ID || cancelled.Quantity != 10 || cancelled.RemainingQty != 4 {
		t.Fatalf("cancelled order = %+v; want quantity 10 and remaining 4", cancelled)
	}
}

func TestCancelOrderRejectsMissingSymbolWithoutCreatingBook(t *testing.T) {
	engine := NewEngine()
	if _, err := engine.CancelOrder("UNKNOWN", "order-1"); !errors.Is(err, ErrOrderBookNotFound) {
		t.Fatalf("CancelOrder() error = %v; want ErrOrderBookNotFound", err)
	}
	if len(engine.books) != 0 {
		t.Fatal("CancelOrder() created a book for an unknown symbol")
	}
}

func TestCancelOrderRejectsMissingOrder(t *testing.T) {
	engine := NewEngine()
	if _, err := engine.GetOrCreateOrderBook("INFY"); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.CancelOrder("INFY", "missing"); !errors.Is(err, orderbook.ErrOrderNotFound) {
		t.Fatalf("CancelOrder() error = %v; want ErrOrderNotFound", err)
	}
}

func TestCancelOrderDoesNotRemoveOrderFromAnotherSymbol(t *testing.T) {
	engine := NewEngine()
	infyOrder := validEngineOrder("shared-id", "INFY")
	tcsOrder := validEngineOrder("shared-id", "TCS")
	if err := engine.AddOrderToBook(infyOrder); err != nil {
		t.Fatal(err)
	}
	if err := engine.AddOrderToBook(tcsOrder); err != nil {
		t.Fatal(err)
	}

	if _, err := engine.CancelOrder("TCS", "shared-id"); err != nil {
		t.Fatalf("CancelOrder() error = %v", err)
	}
	if best, err := engine.books["INFY"].GetBestBuy(); err != nil || best.ID != infyOrder.ID {
		t.Fatalf("INFY order after TCS cancellation = %+v, err=%v", best, err)
	}
	if _, err := engine.books["TCS"].GetBestBuy(); !errors.Is(err, orderbook.ErrOrderBookEmpty) {
		t.Fatalf("TCS book after cancellation error = %v; want empty book", err)
	}
}

func validEngineOrder(id, symbol string) matchingmodel.Order {
	return matchingmodel.Order{
		ID: id, Symbol: symbol, Side: matchingmodel.SideBuy,
		PricePaise: 1250, Quantity: 3, RemainingQty: 3,
		CreatedAt: time.Date(2026, time.December, 14, 10, 0, 0, 0, time.UTC),
	}
}

package engine

import (
	"errors"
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

func validEngineOrder(id, symbol string) matchingmodel.Order {
	return matchingmodel.Order{
		ID: id, Symbol: symbol, Side: matchingmodel.SideBuy,
		PricePaise: 1250, Quantity: 3, RemainingQty: 3,
		CreatedAt: time.Date(2026, time.December, 14, 10, 0, 0, 0, time.UTC),
	}
}

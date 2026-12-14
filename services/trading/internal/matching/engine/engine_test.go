package engine

import "testing"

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

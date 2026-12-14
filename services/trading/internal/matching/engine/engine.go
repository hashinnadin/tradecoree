package engine

import (
	"errors"
	"strings"

	"github.com/hashinnadin/TradeCore/services/trading/internal/matching/orderbook"
)

var ErrInvalidSymbol = errors.New("stock symbol is required")

// Engine owns the order books used by the Trading Service matching engine.
type Engine struct {
	books map[string]*orderbook.OrderBook
}

// NewEngine creates an engine with an initialized order-book registry.
func NewEngine() *Engine {
	return &Engine{books: make(map[string]*orderbook.OrderBook)}
}

// GetOrCreateOrderBook returns the book for a normalized symbol, creating it
// when the symbol has not been seen before.
func (engine *Engine) GetOrCreateOrderBook(symbol string) (*orderbook.OrderBook, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol == "" {
		return nil, ErrInvalidSymbol
	}
	if book, exists := engine.books[symbol]; exists {
		return book, nil
	}
	book := orderbook.NewOrderBook()
	engine.books[symbol] = book
	return book, nil
}

package engine

import (
	"errors"
	"fmt"
	"strings"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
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
	symbol = normalizeSymbol(symbol)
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

// AddOrderToBook validates an order and adds it to the book for its symbol.
func (engine *Engine) AddOrderToBook(order matchingmodel.Order) error {
	if err := order.Validate(); err != nil {
		return fmt.Errorf("validate matching order: %w", err)
	}
	order.Symbol = normalizeSymbol(order.Symbol)
	book, err := engine.GetOrCreateOrderBook(order.Symbol)
	if err != nil {
		return err
	}
	if err := book.AddOrder(order); err != nil {
		return fmt.Errorf("add order to %s book: %w", order.Symbol, err)
	}
	return nil
}

func normalizeSymbol(symbol string) string {
	return strings.ToUpper(strings.TrimSpace(symbol))
}

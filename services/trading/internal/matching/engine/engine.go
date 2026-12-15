package engine

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
	"github.com/hashinnadin/TradeCore/services/trading/internal/matching/orderbook"
)

var (
	ErrInvalidSymbol     = errors.New("stock symbol is required")
	ErrOrderBookNotFound = errors.New("order book not found")
)

// Engine owns the order books used by the Trading Service matching engine.
type Engine struct {
	mu    sync.Mutex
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
	engine.mu.Lock()
	defer engine.mu.Unlock()

	if book, exists := engine.books[symbol]; exists {
		return book, nil
	}
	book := orderbook.NewOrderBook()
	engine.books[symbol] = book
	return book, nil
}

// GetOrderBook returns the existing book for a normalized symbol without
// creating a new one.
func (engine *Engine) GetOrderBook(symbol string) (*orderbook.OrderBook, error) {
	symbol = normalizeSymbol(symbol)
	if symbol == "" {
		return nil, ErrInvalidSymbol
	}

	engine.mu.Lock()
	defer engine.mu.Unlock()

	book, exists := engine.books[symbol]
	if !exists {
		return nil, fmt.Errorf("%w: %s", ErrOrderBookNotFound, symbol)
	}
	return book, nil
}

// GetSnapshot returns an independent snapshot from the existing book for
// symbol. It does not create a book when the symbol is unknown.
func (engine *Engine) GetSnapshot(symbol string) (orderbook.Snapshot, error) {
	book, err := engine.GetOrderBook(symbol)
	if err != nil {
		return orderbook.Snapshot{}, err
	}
	return book.GetSnapshot(), nil
}

// AddOrderToBook validates an order and adds it to the book for its symbol.
func (engine *Engine) AddOrderToBook(order matchingmodel.Order) error {
	order.Symbol = normalizeSymbol(order.Symbol)
	if err := order.Validate(); err != nil {
		return fmt.Errorf("validate matching order: %w", err)
	}
	book, err := engine.GetOrCreateOrderBook(order.Symbol)
	if err != nil {
		return err
	}
	if err := book.AddOrder(order); err != nil {
		return fmt.Errorf("add order to %s book: %w", order.Symbol, err)
	}
	return nil
}

// MatchIncomingOrder normalizes and validates an order, then delegates matching
// to the OrderBook for its symbol. The book registry lock is released before
// matching; OrderBook provides synchronization for its own mutations.
func (engine *Engine) MatchIncomingOrder(order matchingmodel.Order) ([]orderbook.MatchResult, matchingmodel.Order, error) {
	order.Symbol = normalizeSymbol(order.Symbol)
	if order.Symbol == "" {
		return nil, order, ErrInvalidSymbol
	}
	if err := order.Validate(); err != nil {
		return nil, order, fmt.Errorf("validate matching order: %w", err)
	}

	book, err := engine.GetOrCreateOrderBook(order.Symbol)
	if err != nil {
		return nil, order, err
	}
	results, updatedOrder, err := book.MatchIncomingOrder(order)
	if err != nil {
		return nil, updatedOrder, fmt.Errorf("match order in %s book: %w", order.Symbol, err)
	}
	return results, updatedOrder, nil
}

// CancelOrder removes an active order from the existing book for symbol. It
// does not create a book when the symbol has not been seen by the engine.
func (engine *Engine) CancelOrder(symbol, orderID string) (matchingmodel.Order, error) {
	symbol = normalizeSymbol(symbol)
	if symbol == "" {
		return matchingmodel.Order{}, ErrInvalidSymbol
	}

	engine.mu.Lock()
	book, exists := engine.books[symbol]
	engine.mu.Unlock()
	if !exists {
		return matchingmodel.Order{}, fmt.Errorf("%w: %s", ErrOrderBookNotFound, symbol)
	}

	cancelled, err := book.CancelOrder(orderID)
	if err != nil {
		return matchingmodel.Order{}, fmt.Errorf("cancel order %s from %s book: %w", orderID, symbol, err)
	}
	return cancelled, nil
}

func normalizeSymbol(symbol string) string {
	return strings.ToUpper(strings.TrimSpace(symbol))
}

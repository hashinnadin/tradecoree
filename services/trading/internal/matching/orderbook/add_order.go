package orderbook

import (
	"errors"
	"fmt"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

var (
	ErrDuplicateOrderID   = errors.New("order ID already exists in order book")
	ErrOrderFullyConsumed = errors.New("order has no remaining quantity")
)

// AddOrder validates and adds an order to its side's price level. Orders at
// the same price are appended in arrival order.
func (book *OrderBook) AddOrder(order matchingmodel.Order) error {
	if err := order.Validate(); err != nil {
		return fmt.Errorf("invalid matching order: %w", err)
	}
	if order.RemainingQty == 0 {
		return ErrOrderFullyConsumed
	}

	book.mu.Lock()
	defer book.mu.Unlock()

	if _, exists := book.ordersByID[order.ID]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateOrderID, order.ID)
	}
	book.addOrderLocked(order)
	return nil
}

// addOrderLocked inserts an already-validated, unique order. The caller must
// hold book.mu.
func (book *OrderBook) addOrderLocked(order matchingmodel.Order) {
	price := order.PricePaise
	switch order.Side {
	case matchingmodel.SideBuy:
		level := book.buyLevels[price]
		if level == nil {
			level = &PriceLevel{Price: price}
			book.buyLevels[price] = level
			book.insertBuyPrice(price)
		}
		book.appendOrder(level, order)
	case matchingmodel.SideSell:
		level := book.sellLevels[price]
		if level == nil {
			level = &PriceLevel{Price: price}
			book.sellLevels[price] = level
			book.insertSellPrice(price)
		}
		book.appendOrder(level, order)
	default:
		// Validate currently rejects unknown sides. Keep this guard so a future
		// side change cannot create an order without a price-level index.
		return
	}
}

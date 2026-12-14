package orderbook

import (
	"fmt"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

// CancelOrder removes an order from the book and returns its current state.
// The returned order retains its original quantity and remaining quantity;
// any already executed quantity is not reversed.
func (book *OrderBook) CancelOrder(orderID string) (matchingmodel.Order, error) {
	book.mu.Lock()
	defer book.mu.Unlock()

	node, exists := book.ordersByID[orderID]
	if !exists {
		return matchingmodel.Order{}, fmt.Errorf("%w: %s", ErrOrderNotFound, orderID)
	}
	if node.Level == nil {
		return matchingmodel.Order{}, fmt.Errorf("order %s has no price level", orderID)
	}

	cancelled := node.Order
	book.removeNodeLocked(node)
	return cancelled, nil
}

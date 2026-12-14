package orderbook

import (
	"errors"
	"fmt"
	"sort"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

var ErrOrderNotFound = errors.New("order not found in order book")

// RemoveOrder unlinks an order from its FIFO price level and indexes.
func (book *OrderBook) RemoveOrder(orderID string) error {
	book.mu.Lock()
	defer book.mu.Unlock()

	node, exists := book.ordersByID[orderID]
	if !exists {
		return fmt.Errorf("%w: %s", ErrOrderNotFound, orderID)
	}
	if node.Level == nil {
		return fmt.Errorf("order %s has no price level", orderID)
	}
	if node.Order.Side != matchingmodel.SideBuy && node.Order.Side != matchingmodel.SideSell {
		return fmt.Errorf("cannot remove order with unsupported side %q", node.Order.Side)
	}
	book.removeNodeLocked(node)
	return nil
}

// removeNodeLocked unlinks a known-valid node. The caller must hold book.mu.
func (book *OrderBook) removeNodeLocked(node *OrderNode) {
	level := node.Level
	side := node.Order.Side
	price := level.Price
	if node.Prev == nil {
		level.Head = node.Next
	} else {
		node.Prev.Next = node.Next
	}
	if node.Next == nil {
		level.Tail = node.Prev
	} else {
		node.Next.Prev = node.Prev
	}
	delete(book.ordersByID, node.Order.ID)
	node.Prev = nil
	node.Next = nil
	node.Level = nil

	if level.Head == nil {
		switch side {
		case matchingmodel.SideBuy:
			delete(book.buyLevels, price)
			book.buyPrices = removeSortedPrice(book.buyPrices, price, true)
		case matchingmodel.SideSell:
			delete(book.sellLevels, price)
			book.sellPrices = removeSortedPrice(book.sellPrices, price, false)
		}
	}
}

// removeSortedPrice removes price from an ascending or descending price index.
func removeSortedPrice(prices []int64, price int64, descending bool) []int64 {
	index := sort.Search(len(prices), func(i int) bool {
		if descending {
			return prices[i] <= price
		}
		return prices[i] >= price
	})
	if index == len(prices) || prices[index] != price {
		return prices
	}
	copy(prices[index:], prices[index+1:])
	return prices[:len(prices)-1]
}

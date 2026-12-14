package orderbook

import (
	"sort"
	"sync"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

// PriceLevel keeps orders at one price in arrival order.
type PriceLevel struct {
	Price int64
	Head  *OrderNode
	Tail  *OrderNode
}

// OrderNode links an order into its price level's FIFO list.
type OrderNode struct {
	Order matchingmodel.Order
	Prev  *OrderNode
	Next  *OrderNode
	Level *PriceLevel
}

// OrderBook stores separate price levels for bids and asks. Its mutex protects
// all maps, price slices, and linked lists as a single consistent structure.
type OrderBook struct {
	mu         sync.Mutex
	buyLevels  map[int64]*PriceLevel
	buyPrices  []int64
	sellLevels map[int64]*PriceLevel
	sellPrices []int64
	ordersByID map[string]*OrderNode
}

// NewOrderBook returns an empty order book with initialized indexes.
func NewOrderBook() *OrderBook {
	return &OrderBook{
		buyLevels:  make(map[int64]*PriceLevel),
		buyPrices:  make([]int64, 0),
		sellLevels: make(map[int64]*PriceLevel),
		sellPrices: make([]int64, 0),
		ordersByID: make(map[string]*OrderNode),
	}
}

// appendOrder appends an order to the tail of a price level, preserving FIFO.
// Callers must hold the order book mutex while mutating the book.
func (book *OrderBook) appendOrder(level *PriceLevel, order matchingmodel.Order) *OrderNode {
	node := &OrderNode{Order: order, Level: level, Prev: level.Tail}
	if level.Tail == nil {
		level.Head = node
	} else {
		level.Tail.Next = node
	}
	level.Tail = node
	book.ordersByID[order.ID] = node
	return node
}

// insertBuyPrice inserts a price into the bid index in descending order.
// Existing prices are left unchanged.
func (book *OrderBook) insertBuyPrice(price int64) {
	index := sort.Search(len(book.buyPrices), func(i int) bool {
		return book.buyPrices[i] <= price
	})
	if index < len(book.buyPrices) && book.buyPrices[index] == price {
		return
	}
	book.buyPrices = append(book.buyPrices, 0)
	copy(book.buyPrices[index+1:], book.buyPrices[index:])
	book.buyPrices[index] = price
}

// insertSellPrice inserts a price into the ask index in ascending order.
// Existing prices are left unchanged.
func (book *OrderBook) insertSellPrice(price int64) {
	index := sort.Search(len(book.sellPrices), func(i int) bool {
		return book.sellPrices[i] >= price
	})
	if index < len(book.sellPrices) && book.sellPrices[index] == price {
		return
	}
	book.sellPrices = append(book.sellPrices, 0)
	copy(book.sellPrices[index+1:], book.sellPrices[index:])
	book.sellPrices[index] = price
}

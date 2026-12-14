package orderbook

import matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"

// Snapshot contains copies of active orders in price-time priority order.
type Snapshot struct {
	BuyOrders  []matchingmodel.Order
	SellOrders []matchingmodel.Order
}

// GetSnapshot returns independent copies of active BUY and SELL orders. Each
// side is ordered by price priority and then FIFO within each price level.
func (book *OrderBook) GetSnapshot() Snapshot {
	book.mu.Lock()
	defer book.mu.Unlock()

	snapshot := Snapshot{
		BuyOrders:  make([]matchingmodel.Order, 0, len(book.ordersByID)),
		SellOrders: make([]matchingmodel.Order, 0, len(book.ordersByID)),
	}
	for _, price := range book.buyPrices {
		if level := book.buyLevels[price]; level != nil {
			for node := level.Head; node != nil; node = node.Next {
				snapshot.BuyOrders = append(snapshot.BuyOrders, node.Order)
			}
		}
	}
	for _, price := range book.sellPrices {
		if level := book.sellLevels[price]; level != nil {
			for node := level.Head; node != nil; node = node.Next {
				snapshot.SellOrders = append(snapshot.SellOrders, node.Order)
			}
		}
	}
	return snapshot
}

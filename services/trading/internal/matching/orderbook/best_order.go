package orderbook

import (
	"errors"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

var ErrOrderBookEmpty = errors.New("order book has no orders on requested side")

// GetBestBuy returns a copy of the first order at the highest BUY price.
func (book *OrderBook) GetBestBuy() (matchingmodel.Order, error) {
	book.mu.Lock()
	defer book.mu.Unlock()

	if len(book.buyPrices) == 0 {
		return matchingmodel.Order{}, ErrOrderBookEmpty
	}
	level := book.buyLevels[book.buyPrices[0]]
	if level == nil || level.Head == nil {
		return matchingmodel.Order{}, ErrOrderBookEmpty
	}
	return level.Head.Order, nil
}

// GetBestSell returns a copy of the first order at the lowest SELL price.
func (book *OrderBook) GetBestSell() (matchingmodel.Order, error) {
	book.mu.Lock()
	defer book.mu.Unlock()

	if len(book.sellPrices) == 0 {
		return matchingmodel.Order{}, ErrOrderBookEmpty
	}
	level := book.sellLevels[book.sellPrices[0]]
	if level == nil || level.Head == nil {
		return matchingmodel.Order{}, ErrOrderBookEmpty
	}
	return level.Head.Order, nil
}

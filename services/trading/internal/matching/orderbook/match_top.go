package orderbook

import matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"

// MatchResult contains order snapshots after applying the matched quantity.
type MatchResult struct {
	BuyOrder  matchingmodel.Order
	SellOrder matchingmodel.Order
	Quantity  int64
}

// MatchTop matches the highest BUY against the lowest SELL once. It returns
// false when either side is empty or the best prices do not cross.
func (book *OrderBook) MatchTop() (MatchResult, bool) {
	book.mu.Lock()
	defer book.mu.Unlock()

	if len(book.buyPrices) == 0 || len(book.sellPrices) == 0 {
		return MatchResult{}, false
	}

	buyLevel := book.buyLevels[book.buyPrices[0]]
	sellLevel := book.sellLevels[book.sellPrices[0]]
	if buyLevel == nil || buyLevel.Head == nil || sellLevel == nil || sellLevel.Head == nil {
		return MatchResult{}, false
	}
	buyNode, sellNode := buyLevel.Head, sellLevel.Head
	if buyNode.Order.PricePaise < sellNode.Order.PricePaise || buyNode.Order.RemainingQty <= 0 || sellNode.Order.RemainingQty <= 0 {
		return MatchResult{}, false
	}

	quantity := buyNode.Order.RemainingQty
	if sellNode.Order.RemainingQty < quantity {
		quantity = sellNode.Order.RemainingQty
	}
	buyNode.Order.RemainingQty -= quantity
	sellNode.Order.RemainingQty -= quantity
	result := MatchResult{BuyOrder: buyNode.Order, SellOrder: sellNode.Order, Quantity: quantity}

	if buyNode.Order.RemainingQty == 0 {
		book.removeNodeLocked(buyNode)
	}
	if sellNode.Order.RemainingQty == 0 {
		book.removeNodeLocked(sellNode)
	}
	return result, true
}

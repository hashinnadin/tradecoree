package orderbook

import matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"

// MatchResult contains order snapshots after applying the matched quantity.
type MatchResult struct {
	BuyOrder            matchingmodel.Order
	SellOrder           matchingmodel.Order
	Quantity            int64
	ExecutionPricePaise int64
}

// MatchTop matches the highest BUY against the lowest SELL once. It returns
// false when either side is empty or the best prices do not cross.
func (book *OrderBook) MatchTop() (MatchResult, bool) {
	book.mu.Lock()
	defer book.mu.Unlock()

	buyNode, sellNode := book.bestBuyNodeLocked(), book.bestSellNodeLocked()
	if buyNode == nil || sellNode == nil || !pricesCross(buyNode.Order.PricePaise, sellNode.Order.PricePaise) ||
		buyNode.Order.RemainingQty <= 0 || sellNode.Order.RemainingQty <= 0 {
		return MatchResult{}, false
	}

	// Equal timestamps use the BUY price as a deterministic fallback because
	// the order model has no cross-side arrival sequence.
	restingOrder := &buyNode.Order
	if sellNode.Order.CreatedAt.Before(buyNode.Order.CreatedAt) {
		restingOrder = &sellNode.Order
	}
	return book.matchOrdersLocked(&buyNode.Order, &sellNode.Order, buyNode, sellNode, restingOrder), true
}

func (book *OrderBook) bestBuyNodeLocked() *OrderNode {
	if len(book.buyPrices) == 0 {
		return nil
	}
	level := book.buyLevels[book.buyPrices[0]]
	if level == nil {
		return nil
	}
	return level.Head
}

func (book *OrderBook) bestSellNodeLocked() *OrderNode {
	if len(book.sellPrices) == 0 {
		return nil
	}
	level := book.sellLevels[book.sellPrices[0]]
	if level == nil {
		return nil
	}
	return level.Head
}

func pricesCross(buyPrice, sellPrice int64) bool { return buyPrice >= sellPrice }

// matchOrdersLocked applies one match. Incoming orders have a nil node and are
// updated in place; resting orders are unlinked when fully filled.
func (book *OrderBook) matchOrdersLocked(
	buyOrder, sellOrder *matchingmodel.Order,
	buyNode, sellNode *OrderNode,
	restingOrder *matchingmodel.Order,
) MatchResult {
	quantity := buyOrder.RemainingQty
	if sellOrder.RemainingQty < quantity {
		quantity = sellOrder.RemainingQty
	}
	buyOrder.RemainingQty -= quantity
	sellOrder.RemainingQty -= quantity
	result := MatchResult{
		BuyOrder: *buyOrder, SellOrder: *sellOrder,
		Quantity: quantity, ExecutionPricePaise: restingOrder.PricePaise,
	}
	if buyNode != nil && buyOrder.RemainingQty == 0 {
		book.removeNodeLocked(buyNode)
	}
	if sellNode != nil && sellOrder.RemainingQty == 0 {
		book.removeNodeLocked(sellNode)
	}
	return result
}

package orderbook

import (
	"fmt"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

// MatchIncomingOrder matches an incoming order against crossing orders on the
// opposite side. Any unfilled remainder is added to its own book side.
func (book *OrderBook) MatchIncomingOrder(incoming matchingmodel.Order) ([]MatchResult, matchingmodel.Order, error) {
	if err := incoming.Validate(); err != nil {
		return nil, incoming, fmt.Errorf("validate incoming order: %w", err)
	}
	if incoming.RemainingQty == 0 {
		return nil, incoming, ErrOrderFullyConsumed
	}

	book.mu.Lock()
	defer book.mu.Unlock()

	if _, exists := book.ordersByID[incoming.ID]; exists {
		return nil, incoming, fmt.Errorf("%w: %s", ErrDuplicateOrderID, incoming.ID)
	}

	results := make([]MatchResult, 0)
	for incoming.RemainingQty > 0 {
		switch incoming.Side {
		case matchingmodel.SideBuy:
			sellNode := book.bestSellNodeLocked()
			if sellNode == nil || !pricesCross(incoming.PricePaise, sellNode.Order.PricePaise) || sellNode.Order.RemainingQty <= 0 {
				book.addOrderLocked(incoming)
				return results, incoming, nil
			}
			results = append(results, book.matchOrdersLocked(&incoming, &sellNode.Order, nil, sellNode, &sellNode.Order))
		case matchingmodel.SideSell:
			buyNode := book.bestBuyNodeLocked()
			if buyNode == nil || !pricesCross(buyNode.Order.PricePaise, incoming.PricePaise) || buyNode.Order.RemainingQty <= 0 {
				book.addOrderLocked(incoming)
				return results, incoming, nil
			}
			results = append(results, book.matchOrdersLocked(&buyNode.Order, &incoming, buyNode, nil, &buyNode.Order))
		default:
			return nil, incoming, fmt.Errorf("invalid incoming order side %q", incoming.Side)
		}
	}
	return results, incoming, nil
}

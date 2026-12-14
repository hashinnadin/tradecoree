package orderbook

import (
	"errors"
	"testing"

	matchingmodel "github.com/hashinnadin/TradeCore/services/trading/internal/matching/model"
)

func TestGetBestBuyAndSellOnEmptyBook(t *testing.T) {
	book := NewOrderBook()
	if _, err := book.GetBestBuy(); !errors.Is(err, ErrOrderBookEmpty) {
		t.Fatalf("GetBestBuy() error = %v, want ErrOrderBookEmpty", err)
	}
	if _, err := book.GetBestSell(); !errors.Is(err, ErrOrderBookEmpty) {
		t.Fatalf("GetBestSell() error = %v, want ErrOrderBookEmpty", err)
	}
	if len(book.buyPrices) != 0 || len(book.sellPrices) != 0 || len(book.ordersByID) != 0 {
		t.Fatal("reading an empty book modified it")
	}
}

func TestGetBestOrdersUsePricePriority(t *testing.T) {
	book := NewOrderBook()
	addBookTestOrder(t, book, "buy-low", matchingmodel.SideBuy, 900)
	addBookTestOrder(t, book, "buy-best", matchingmodel.SideBuy, 1100)
	addBookTestOrder(t, book, "sell-high", matchingmodel.SideSell, 1200)
	addBookTestOrder(t, book, "sell-best", matchingmodel.SideSell, 1000)

	buy, err := book.GetBestBuy()
	if err != nil || buy.ID != "buy-best" || buy.PricePaise != 1100 {
		t.Fatalf("best BUY = %+v, err %v", buy, err)
	}
	sell, err := book.GetBestSell()
	if err != nil || sell.ID != "sell-best" || sell.PricePaise != 1000 {
		t.Fatalf("best SELL = %+v, err %v", sell, err)
	}
}

func TestGetBestOrdersUseFIFOAtSamePriceAndReturnCopies(t *testing.T) {
	book := NewOrderBook()
	addBookTestOrder(t, book, "buy-first", matchingmodel.SideBuy, 1000)
	addBookTestOrder(t, book, "buy-second", matchingmodel.SideBuy, 1000)
	addBookTestOrder(t, book, "sell-first", matchingmodel.SideSell, 1000)
	addBookTestOrder(t, book, "sell-second", matchingmodel.SideSell, 1000)

	buyNode := book.buyLevels[1000].Head
	sellNode := book.sellLevels[1000].Head
	buy, err := book.GetBestBuy()
	if err != nil || buy.ID != "buy-first" {
		t.Fatalf("best BUY at same price = %+v, err %v", buy, err)
	}
	sell, err := book.GetBestSell()
	if err != nil || sell.ID != "sell-first" {
		t.Fatalf("best SELL at same price = %+v, err %v", sell, err)
	}

	buy.ID = "changed-copy"
	sell.RemainingQty = 0
	if buyNode.Order.ID != "buy-first" || sellNode.Order.ID != "sell-first" || sellNode.Order.RemainingQty == 0 {
		t.Fatal("best-order result exposed mutable internal order data")
	}
}

func TestBestBuyAndSellRemainIndependent(t *testing.T) {
	book := NewOrderBook()
	addBookTestOrder(t, book, "buy", matchingmodel.SideBuy, 1250)
	addBookTestOrder(t, book, "sell", matchingmodel.SideSell, 1250)

	buy, buyErr := book.GetBestBuy()
	sell, sellErr := book.GetBestSell()
	if buyErr != nil || buy.ID != "buy" || buy.Side != matchingmodel.SideBuy {
		t.Fatalf("best BUY = %+v, err %v", buy, buyErr)
	}
	if sellErr != nil || sell.ID != "sell" || sell.Side != matchingmodel.SideSell {
		t.Fatalf("best SELL = %+v, err %v", sell, sellErr)
	}
}

func addBookTestOrder(t *testing.T, book *OrderBook, id string, side matchingmodel.Side, price int64) {
	t.Helper()
	order := testMatchingOrder(id)
	order.Side, order.PricePaise = side, price
	if err := book.AddOrder(order); err != nil {
		t.Fatalf("AddOrder(%s) error = %v", id, err)
	}
}

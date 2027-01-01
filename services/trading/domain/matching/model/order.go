package model

import (
	"errors"
	"strings"
	"time"
)

// Side identifies whether a matching-engine order buys or sells an instrument.
type Side string

const (
	SideBuy  Side = "BUY"
	SideSell Side = "SELL"
)

// Order is the matching engine's in-memory representation of an order.
// Prices use integer paise to avoid floating-point rounding.
type Order struct {
	ID           string
	Symbol       string
	Side         Side
	PricePaise   int64
	Quantity     int64
	RemainingQty int64
	CreatedAt    time.Time
}

// Validate checks the required order fields and quantity/price bounds.
func (o Order) Validate() error {
	if strings.TrimSpace(o.ID) == "" {
		return errors.New("order ID is required")
	}
	if strings.TrimSpace(o.Symbol) == "" {
		return errors.New("order symbol is required")
	}
	if o.Side != SideBuy && o.Side != SideSell {
		return errors.New("order side must be BUY or SELL")
	}
	if o.PricePaise <= 0 {
		return errors.New("order price must be greater than zero paise")
	}
	if o.Quantity <= 0 {
		return errors.New("order quantity must be greater than zero")
	}
	if o.RemainingQty < 0 || o.RemainingQty > o.Quantity {
		return errors.New("remaining quantity must be between zero and order quantity")
	}
	if o.CreatedAt.IsZero() {
		return errors.New("order creation timestamp is required")
	}
	return nil
}

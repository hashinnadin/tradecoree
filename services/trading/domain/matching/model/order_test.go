package model

import (
	"testing"
	"time"
)

func TestOrderValidateAcceptsValidOrders(t *testing.T) {
	base := Order{
		ID: "order-1", Symbol: "INFY", Side: SideBuy,
		PricePaise: 150025, Quantity: 10, RemainingQty: 4,
		CreatedAt: time.Date(2026, time.December, 12, 10, 0, 0, 0, time.UTC),
	}
	tests := []struct {
		name string
		edit func(*Order)
	}{
		{name: "buy", edit: func(o *Order) { o.Side = SideBuy }},
		{name: "sell", edit: func(o *Order) { o.Side = SideSell }},
		{name: "zero remaining quantity", edit: func(o *Order) { o.RemainingQty = 0 }},
		{name: "unfilled", edit: func(o *Order) { o.RemainingQty = o.Quantity }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			order := base
			tt.edit(&order)
			if err := order.Validate(); err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestOrderValidateRejectsInvalidOrders(t *testing.T) {
	base := Order{
		ID: "order-1", Symbol: "INFY", Side: SideBuy,
		PricePaise: 150025, Quantity: 10, RemainingQty: 4,
		CreatedAt: time.Date(2026, time.December, 12, 10, 0, 0, 0, time.UTC),
	}
	tests := []struct {
		name string
		edit func(*Order)
	}{
		{name: "missing ID", edit: func(o *Order) { o.ID = " " }},
		{name: "missing symbol", edit: func(o *Order) { o.Symbol = "" }},
		{name: "invalid side", edit: func(o *Order) { o.Side = "HOLD" }},
		{name: "zero price", edit: func(o *Order) { o.PricePaise = 0 }},
		{name: "negative price", edit: func(o *Order) { o.PricePaise = -1 }},
		{name: "zero quantity", edit: func(o *Order) { o.Quantity = 0 }},
		{name: "negative quantity", edit: func(o *Order) { o.Quantity = -1 }},
		{name: "negative remaining quantity", edit: func(o *Order) { o.RemainingQty = -1 }},
		{name: "remaining exceeds quantity", edit: func(o *Order) { o.RemainingQty = o.Quantity + 1 }},
		{name: "missing creation timestamp", edit: func(o *Order) { o.CreatedAt = time.Time{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			order := base
			tt.edit(&order)
			if err := order.Validate(); err == nil {
				t.Fatal("Validate() error = nil, want validation error")
			}
		})
	}
}

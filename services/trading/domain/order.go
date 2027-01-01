package domain

import (
	"time"

	"github.com/google/uuid"
)

type OrderSide string

const (
	OrderSideBuy  OrderSide = "BUY"
	OrderSideSell OrderSide = "SELL"
)

type OrderType string

const (
	OrderTypeMarket OrderType = "MARKET"
	OrderTypeLimit  OrderType = "LIMIT"
)

type OrderStatus string

const (
	OrderStatusPending         OrderStatus = "PENDING"
	OrderStatusReserved        OrderStatus = "RESERVED"
	OrderStatusOpen            OrderStatus = "OPEN"
	OrderStatusPartiallyFilled OrderStatus = "PARTIALLY_FILLED"
	OrderStatusFilled          OrderStatus = "FILLED"
	OrderStatusCancelled       OrderStatus = "CANCELLED"
	OrderStatusRejected        OrderStatus = "REJECTED"
	OrderStatusExpired         OrderStatus = "EXPIRED"
)

type TimeInForce string

const (
	TimeInForceDay TimeInForce = "DAY"
	TimeInForceGTC TimeInForce = "GTC"
	TimeInForceGTD TimeInForce = "GTD"
)

// Order contains business state only. Persistence mappings live in adapters.
type Order struct {
	ID                    uuid.UUID
	UserID                uuid.UUID
	IdempotencyKey        string
	RequestHash           string
	Symbol                string
	Side                  OrderSide
	Type                  OrderType
	TimeInForce           TimeInForce
	ExpireAt              *time.Time
	Status                OrderStatus
	Quantity              int64
	FilledQuantity        int64
	LimitPricePaise       *int64
	AverageFillPricePaise *int64
	ReservedCashPaise     int64
	ReservedQuantity      int64
	RejectCode            *string
	CreatedAt             time.Time
	UpdatedAt             time.Time
	AcceptedAt            *time.Time
	ClosedAt              *time.Time
	Version               int64
}

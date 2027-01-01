package model

import "github.com/hashinnadin/TradeCore/services/trading/domain"

type OrderSide = domain.OrderSide

const (
	OrderSideBuy  = domain.OrderSideBuy
	OrderSideSell = domain.OrderSideSell
)

type OrderType = domain.OrderType

const (
	OrderTypeMarket = domain.OrderTypeMarket
	OrderTypeLimit  = domain.OrderTypeLimit
)

type OrderStatus = domain.OrderStatus

const (
	OrderStatusPending         = domain.OrderStatusPending
	OrderStatusReserved        = domain.OrderStatusReserved
	OrderStatusOpen            = domain.OrderStatusOpen
	OrderStatusPartiallyFilled = domain.OrderStatusPartiallyFilled
	OrderStatusFilled          = domain.OrderStatusFilled
	OrderStatusCancelled       = domain.OrderStatusCancelled
	OrderStatusRejected        = domain.OrderStatusRejected
	OrderStatusExpired         = domain.OrderStatusExpired
)

type TimeInForce = domain.TimeInForce

const (
	TimeInForceDay = domain.TimeInForceDay
	TimeInForceGTC = domain.TimeInForceGTC
	TimeInForceGTD = domain.TimeInForceGTD
)

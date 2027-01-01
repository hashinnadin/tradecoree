package model

import "github.com/hashinnadin/TradeCore/services/trading/domain"

var ErrInvalidOrderStatusTransition = domain.ErrInvalidOrderStatusTransition

func ValidateOrderStatusTransition(from, to OrderStatus) error {
	return domain.ValidateOrderStatusTransition(from, to)
}

func OrderStatusesThatCanTransitionTo(target OrderStatus) []OrderStatus {
	return domain.OrderStatusesThatCanTransitionTo(target)
}

func IsTerminalOrderStatus(status OrderStatus) bool {
	return domain.IsTerminalOrderStatus(status)
}

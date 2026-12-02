package model

import (
	"errors"
	"fmt"
)

var ErrInvalidOrderStatusTransition = errors.New("invalid order status transition")

var allowedOrderStatusTransitions = map[OrderStatus]map[OrderStatus]struct{}{
	OrderStatusPending: {
		OrderStatusReserved:  {},
		OrderStatusCancelled: {},
		OrderStatusRejected:  {},
		OrderStatusExpired:   {},
	},
	OrderStatusReserved: {
		OrderStatusOpen:      {},
		OrderStatusCancelled: {},
		OrderStatusRejected:  {},
		OrderStatusExpired:   {},
	},
	OrderStatusOpen: {
		OrderStatusPartiallyFilled: {},
		OrderStatusFilled:          {},
		OrderStatusCancelled:       {},
		OrderStatusExpired:         {},
	},
	OrderStatusPartiallyFilled: {
		OrderStatusPartiallyFilled: {},
		OrderStatusFilled:          {},
		OrderStatusCancelled:       {},
		OrderStatusExpired:         {},
	},
}

// ValidateOrderStatusTransition reports whether an order may move between the
// supplied lifecycle states. Terminal statuses intentionally have no outgoing
// transitions.
func ValidateOrderStatusTransition(from, to OrderStatus) error {
	if _, ok := allowedOrderStatusTransitions[from][to]; ok {
		return nil
	}
	return fmt.Errorf("%w: %s -> %s", ErrInvalidOrderStatusTransition, from, to)
}

// OrderStatusesThatCanTransitionTo returns the valid source states for a
// target status. It returns a new slice so callers cannot mutate the rules.
func OrderStatusesThatCanTransitionTo(target OrderStatus) []OrderStatus {
	statuses := make([]OrderStatus, 0)
	for _, from := range []OrderStatus{
		OrderStatusPending,
		OrderStatusReserved,
		OrderStatusOpen,
		OrderStatusPartiallyFilled,
	} {
		targets := allowedOrderStatusTransitions[from]
		if _, ok := targets[target]; ok {
			statuses = append(statuses, from)
		}
	}
	return statuses
}

func IsTerminalOrderStatus(status OrderStatus) bool {
	switch status {
	case OrderStatusFilled, OrderStatusCancelled, OrderStatusRejected, OrderStatusExpired:
		return true
	default:
		return false
	}
}

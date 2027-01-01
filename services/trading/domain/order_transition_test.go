package domain

import (
	"errors"
	"testing"
)

func TestValidateOrderStatusTransitionAllowsDefinedTransitions(t *testing.T) {
	allowed := []struct {
		from OrderStatus
		to   OrderStatus
	}{
		{OrderStatusPending, OrderStatusReserved},
		{OrderStatusPending, OrderStatusCancelled},
		{OrderStatusPending, OrderStatusRejected},
		{OrderStatusPending, OrderStatusExpired},
		{OrderStatusReserved, OrderStatusOpen},
		{OrderStatusReserved, OrderStatusCancelled},
		{OrderStatusReserved, OrderStatusRejected},
		{OrderStatusOpen, OrderStatusPartiallyFilled},
		{OrderStatusOpen, OrderStatusFilled},
		{OrderStatusOpen, OrderStatusCancelled},
		{OrderStatusOpen, OrderStatusExpired},
		{OrderStatusPartiallyFilled, OrderStatusPartiallyFilled},
		{OrderStatusPartiallyFilled, OrderStatusFilled},
		{OrderStatusPartiallyFilled, OrderStatusCancelled},
		{OrderStatusPartiallyFilled, OrderStatusExpired},
	}

	for _, transition := range allowed {
		t.Run(string(transition.from)+"_to_"+string(transition.to), func(t *testing.T) {
			if err := ValidateOrderStatusTransition(transition.from, transition.to); err != nil {
				t.Fatalf("ValidateOrderStatusTransition() error = %v", err)
			}
		})
	}
}

func TestValidateOrderStatusTransitionRejectsInvalidAndTerminalTransitions(t *testing.T) {
	statuses := []OrderStatus{
		OrderStatusPending, OrderStatusReserved, OrderStatusOpen,
		OrderStatusPartiallyFilled, OrderStatusFilled,
		OrderStatusCancelled, OrderStatusRejected, OrderStatusExpired,
	}
	invalid := []struct {
		from OrderStatus
		to   OrderStatus
	}{
		{OrderStatusPending, OrderStatusFilled},
		{OrderStatusReserved, OrderStatusPartiallyFilled},
		{OrderStatusOpen, OrderStatusRejected},
		{OrderStatusPartiallyFilled, OrderStatusOpen},
	}
	for _, transition := range invalid {
		t.Run(string(transition.from)+"_to_"+string(transition.to), func(t *testing.T) {
			err := ValidateOrderStatusTransition(transition.from, transition.to)
			if !errors.Is(err, ErrInvalidOrderStatusTransition) {
				t.Fatalf("error = %v, want ErrInvalidOrderStatusTransition", err)
			}
		})
	}

	for _, from := range []OrderStatus{OrderStatusFilled, OrderStatusCancelled, OrderStatusRejected, OrderStatusExpired} {
		for _, to := range statuses {
			t.Run(string(from)+"_to_"+string(to), func(t *testing.T) {
				err := ValidateOrderStatusTransition(from, to)
				if !errors.Is(err, ErrInvalidOrderStatusTransition) {
					t.Fatalf("terminal transition error = %v, want ErrInvalidOrderStatusTransition", err)
				}
			})
		}
	}
}

func TestTerminalOrderStatuses(t *testing.T) {
	for _, status := range []OrderStatus{OrderStatusFilled, OrderStatusCancelled, OrderStatusRejected, OrderStatusExpired} {
		if !IsTerminalOrderStatus(status) {
			t.Errorf("IsTerminalOrderStatus(%s) = false", status)
		}
	}
	for _, status := range []OrderStatus{OrderStatusPending, OrderStatusReserved, OrderStatusOpen, OrderStatusPartiallyFilled} {
		if IsTerminalOrderStatus(status) {
			t.Errorf("IsTerminalOrderStatus(%s) = true", status)
		}
	}
}

package usecase

import (
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/domain"
)

const (
	DefaultOrderHistoryLimit = defaultOrderHistoryLimit
	MaxOrderHistoryLimit     = maxOrderHistoryLimit
)

func ValidateCreateOrderRequest(request CreateOrderRequest) error {
	if request.TimeInForce == "" {
		request.TimeInForce = domain.TimeInForceGTC
	}
	return validateCreateOrderRequest(request)
}

func ValidateOrderHistoryFilters(filters GetOrderHistoryRequest) error {
	return validateOrderHistoryFilters(filters)
}

func HashCreateOrderRequest(request CreateOrderRequest) (string, error) {
	return hashCreateOrderRequest(request)
}

func ResolveOrderExpiry(tif domain.TimeInForce, requested *time.Time, now time.Time) (*time.Time, error) {
	return resolveOrderExpiry(tif, requested, now)
}

func IsOrderCancellable(status domain.OrderStatus) bool {
	return isOrderCancellable(status)
}

func IndiaLocation() *time.Location { return indiaLocation }

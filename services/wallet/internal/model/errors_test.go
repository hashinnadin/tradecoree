package model

import (
	"testing"

	"github.com/hashinnadin/TradeCore/services/wallet/domain"
)

func TestCompatibilityErrorsPreserveDomainIdentity(t *testing.T) {
	tests := []struct {
		modelError  error
		domainError error
	}{
		{ErrInsufficientBalance, domain.ErrInsufficientBalance},
		{ErrInsufficientReservedFunds, domain.ErrInsufficientReservedFunds},
		{ErrWalletNotFound, domain.ErrWalletNotFound},
		{ErrUserIDRequired, domain.ErrUserIDRequired},
		{ErrInvalidWalletOrOrderID, domain.ErrInvalidWalletOrOrderID},
		{ErrInvalidAmount, domain.ErrInvalidAmount},
		{ErrInvalidReleaseAmount, domain.ErrInvalidReleaseAmount},
		{ErrIdempotencyKeyRequired, domain.ErrIdempotencyKeyRequired},
		{ErrIdempotencyKeyConflict, domain.ErrIdempotencyKeyConflict},
		{ErrBalanceOverflow, domain.ErrBalanceOverflow},
		{ErrReservedBalanceOverflow, domain.ErrReservedBalanceOverflow},
		{ErrReleaseExceedsReservation, domain.ErrReleaseExceedsReservation},
		{ErrReleasedExceedsReservation, domain.ErrReleasedExceedsReservation},
		{ErrDuplicateOrderReservation, domain.ErrDuplicateOrderReservation},
		{ErrDuplicateSettlement, domain.ErrDuplicateSettlement},
	}
	for _, test := range tests {
		if test.modelError != test.domainError {
			t.Errorf("compatibility error %q does not preserve domain error identity", test.modelError)
		}
	}
}

package handler

import (
	"testing"

	"github.com/hashinnadin/TradeCore/services/wallet/internal/model"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestToGRPCError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		code codes.Code
	}{
		{name: "invalid amount", err: model.ErrInvalidAmount, code: codes.InvalidArgument},
		{name: "missing idempotency key", err: model.ErrIdempotencyKeyRequired, code: codes.InvalidArgument},
		{name: "reused idempotency key", err: model.ErrIdempotencyKeyConflict, code: codes.AlreadyExists},
		{name: "insufficient available balance", err: model.ErrInsufficientBalance, code: codes.FailedPrecondition},
		{name: "insufficient reserved balance", err: model.ErrInsufficientReservedFunds, code: codes.FailedPrecondition},
		{name: "wallet not found", err: model.ErrWalletNotFound, code: codes.NotFound},
		{name: "balance overflow", err: model.ErrBalanceOverflow, code: codes.OutOfRange},
		{name: "unknown error", err: errUnknownWalletFailure{}, code: codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := status.Code(toGRPCError(tt.err))
			if got != tt.code {
				t.Errorf("toGRPCError() code = %s, want %s", got, tt.code)
			}
		})
	}
}

type errUnknownWalletFailure struct{}

func (errUnknownWalletFailure) Error() string { return "database unavailable" }

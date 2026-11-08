package repository

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestIsDuplicateOrderIdempotencyError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "idempotency constraint violation",
			err: &pgconn.PgError{
				Code:           "23505",
				ConstraintName: orderIdempotencyConstraint,
			},
			want: true,
		},
		{
			name: "different unique constraint",
			err: &pgconn.PgError{
				Code:           "23505",
				ConstraintName: "orders_pkey",
			},
			want: false,
		},
		{
			name: "different database error",
			err:  errors.New("database unavailable"),
			want: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isDuplicateOrderIdempotencyError(test.err); got != test.want {
				t.Fatalf("isDuplicateOrderIdempotencyError() = %v, want %v", got, test.want)
			}
		})
	}
}

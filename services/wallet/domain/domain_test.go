package domain

import "testing"

func TestTransactionTypeValues(t *testing.T) {
	tests := []struct {
		value TransactionType
		want  string
	}{
		{TransactionDeposit, "DEPOSIT"},
		{TransactionWithdraw, "WITHDRAW"},
		{TransactionReserve, "RESERVE"},
		{TransactionRelease, "RELEASE"},
		{TransactionSettle, "SETTLE"},
	}
	for _, test := range tests {
		if string(test.value) != test.want {
			t.Errorf("transaction type = %q, want %q", test.value, test.want)
		}
	}
}

func TestTransactionStatusValues(t *testing.T) {
	tests := []struct {
		value TransactionStatus
		want  string
	}{
		{TransactionPending, "PENDING"},
		{TransactionCompleted, "COMPLETED"},
		{TransactionFailed, "FAILED"},
	}
	for _, test := range tests {
		if string(test.value) != test.want {
			t.Errorf("transaction status = %q, want %q", test.value, test.want)
		}
	}
}

func TestWalletReservationCarriesPaiseAndOrderIdentity(t *testing.T) {
	reservation := WalletReservation{Amount: 12550, IdempotencyKey: "reserve-key"}
	if reservation.Amount != 12550 || reservation.IdempotencyKey != "reserve-key" {
		t.Fatalf("reservation fields were not preserved: %#v", reservation)
	}
}

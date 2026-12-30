package postgres

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/domain"
	"gorm.io/gorm"
)

func TestWalletRecordMappingsPreserveDomainFields(t *testing.T) {
	userID, walletID := uuid.New(), uuid.New()
	deletedAt := time.Date(2026, 4, 5, 6, 7, 8, 0, time.UTC)
	domainWallet := domain.Wallet{
		ID: walletID, UserID: userID, Currency: "INR", AvailableBalance: 12345,
		ReservedBalance: 678, CreatedAt: deletedAt.Add(-time.Hour), UpdatedAt: deletedAt,
		DeletedAt: &deletedAt,
	}
	record := walletToRecord(domainWallet)
	if record.DeletedAt != (gorm.DeletedAt{Time: deletedAt, Valid: true}) {
		t.Fatalf("record deleted_at = %#v", record.DeletedAt)
	}
	got := walletFromRecord(record)
	if got.ID != domainWallet.ID || got.UserID != domainWallet.UserID || got.Currency != domainWallet.Currency ||
		got.AvailableBalance != domainWallet.AvailableBalance || got.ReservedBalance != domainWallet.ReservedBalance ||
		!got.CreatedAt.Equal(domainWallet.CreatedAt) || !got.UpdatedAt.Equal(domainWallet.UpdatedAt) ||
		got.DeletedAt == nil || !got.DeletedAt.Equal(deletedAt) {
		t.Fatalf("domain wallet round trip = %#v", got)
	}
}

func TestTransactionRecordMappingsPreserveDomainFields(t *testing.T) {
	walletID, orderID := uuid.New(), uuid.New()
	createdAt := time.Date(2026, 4, 5, 6, 7, 8, 0, time.UTC)
	domainTransaction := domain.WalletTransaction{
		ID: uuid.New(), WalletID: walletID, Type: domain.TransactionSettle,
		Amount: 9876, Status: domain.TransactionCompleted, IdempotencyKey: "settle-key",
		OrderID: &orderID, CreatedAt: createdAt,
	}
	record := transactionToRecord(domainTransaction)
	got := transactionFromRecord(record)
	if got.ID != domainTransaction.ID || got.WalletID != walletID || got.Type != domain.TransactionSettle ||
		got.Amount != domainTransaction.Amount || got.Status != domain.TransactionCompleted ||
		got.IdempotencyKey != domainTransaction.IdempotencyKey || got.OrderID == nil || *got.OrderID != orderID ||
		!got.CreatedAt.Equal(createdAt) {
		t.Fatalf("domain transaction round trip = %#v", got)
	}
}

func TestReservationMapsToCompletedReserveLedgerEntry(t *testing.T) {
	walletID, orderID := uuid.New(), uuid.New()
	record := reservationToRecord(domain.WalletReservation{
		WalletID: walletID, OrderID: orderID,
		Amount: 1200, IdempotencyKey: "reserve-key",
	})
	if record.WalletID != walletID || record.OrderID == nil || *record.OrderID != orderID ||
		record.Type != domain.TransactionReserve || record.Amount != 1200 ||
		record.Status != domain.TransactionCompleted || record.IdempotencyKey != "reserve-key" {
		t.Fatalf("reservation record = %#v", record)
	}
	reservation, ok := reservationFromRecord(record)
	if !ok || reservation.WalletID != walletID || reservation.OrderID != orderID ||
		reservation.Amount != 1200 || reservation.IdempotencyKey != "reserve-key" {
		t.Fatalf("reservation domain mapping = %#v, valid=%t", reservation, ok)
	}
}

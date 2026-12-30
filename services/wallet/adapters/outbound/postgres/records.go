package postgres

import (
	"time"

	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/wallet/domain"
	"gorm.io/gorm"
)

// WalletRecord is the PostgreSQL representation of domain.Wallet.
type WalletRecord struct {
	ID               uuid.UUID `gorm:"type:uuid;primaryKey"`
	UserID           uuid.UUID `gorm:"type:uuid;not null;uniqueIndex"`
	Currency         string    `gorm:"type:varchar(3);not null;default:INR"`
	AvailableBalance int64     `gorm:"not null;default:0"`
	ReservedBalance  int64     `gorm:"not null;default:0"`
	CreatedAt        time.Time
	UpdatedAt        time.Time
	DeletedAt        gorm.DeletedAt `gorm:"index"`
}

func (WalletRecord) TableName() string { return "wallets" }

func (w *WalletRecord) BeforeCreate(_ *gorm.DB) error {
	if w.ID == uuid.Nil {
		w.ID = uuid.New()
	}
	return nil
}

// WalletTransactionRecord is the persistence representation of the immutable
// domain ledger entry.
type WalletTransactionRecord struct {
	ID             uuid.UUID                `gorm:"type:uuid;primaryKey"`
	WalletID       uuid.UUID                `gorm:"type:uuid;not null;index;uniqueIndex:idx_wallet_transactions_wallet_idempotency"`
	Type           domain.TransactionType   `gorm:"type:varchar(20);not null"`
	Amount         int64                    `gorm:"not null"`
	Status         domain.TransactionStatus `gorm:"type:varchar(20);not null"`
	IdempotencyKey string                   `gorm:"type:varchar(100);not null;uniqueIndex:idx_wallet_transactions_wallet_idempotency"`
	OrderID        *uuid.UUID               `gorm:"type:uuid;index"`
	CreatedAt      time.Time
}

func (WalletTransactionRecord) TableName() string { return "wallet_transactions" }

func (t *WalletTransactionRecord) BeforeCreate(_ *gorm.DB) error {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}
	return nil
}

func walletToRecord(wallet domain.Wallet) WalletRecord {
	record := WalletRecord{
		ID: wallet.ID, UserID: wallet.UserID, Currency: wallet.Currency,
		AvailableBalance: wallet.AvailableBalance, ReservedBalance: wallet.ReservedBalance,
		CreatedAt: wallet.CreatedAt, UpdatedAt: wallet.UpdatedAt,
	}
	if wallet.DeletedAt != nil {
		record.DeletedAt = gorm.DeletedAt{Time: *wallet.DeletedAt, Valid: true}
	}
	return record
}

func walletFromRecord(record WalletRecord) domain.Wallet {
	wallet := domain.Wallet{
		ID: record.ID, UserID: record.UserID, Currency: record.Currency,
		AvailableBalance: record.AvailableBalance, ReservedBalance: record.ReservedBalance,
		CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt,
	}
	if record.DeletedAt.Valid {
		deletedAt := record.DeletedAt.Time
		wallet.DeletedAt = &deletedAt
	}
	return wallet
}

func transactionToRecord(transaction domain.WalletTransaction) WalletTransactionRecord {
	return WalletTransactionRecord{
		ID: transaction.ID, WalletID: transaction.WalletID,
		Type: transaction.Type, Amount: transaction.Amount,
		Status: transaction.Status, IdempotencyKey: transaction.IdempotencyKey,
		OrderID: transaction.OrderID, CreatedAt: transaction.CreatedAt,
	}
}

func transactionFromRecord(record WalletTransactionRecord) domain.WalletTransaction {
	return domain.WalletTransaction{
		ID: record.ID, WalletID: record.WalletID,
		Type: record.Type, Amount: record.Amount,
		Status: record.Status, IdempotencyKey: record.IdempotencyKey,
		OrderID: record.OrderID, CreatedAt: record.CreatedAt,
	}
}

func reservationToRecord(reservation domain.WalletReservation) WalletTransactionRecord {
	orderID := reservation.OrderID
	return transactionToRecord(domain.WalletTransaction{
		WalletID: reservation.WalletID, Type: domain.TransactionReserve,
		Amount: reservation.Amount, Status: domain.TransactionCompleted,
		IdempotencyKey: reservation.IdempotencyKey, OrderID: &orderID, CreatedAt: reservation.CreatedAt,
	})
}

func reservationFromRecord(record WalletTransactionRecord) (domain.WalletReservation, bool) {
	if record.Type != domain.TransactionReserve || record.OrderID == nil {
		return domain.WalletReservation{}, false
	}
	return domain.WalletReservation{
		WalletID: record.WalletID, OrderID: *record.OrderID,
		Amount: record.Amount, IdempotencyKey: record.IdempotencyKey, CreatedAt: record.CreatedAt,
	}, true
}

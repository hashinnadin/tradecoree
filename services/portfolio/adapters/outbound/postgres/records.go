package postgres

import (
	"github.com/google/uuid"
	"github.com/hashinnadin/TradeCore/services/portfolio/domain"
	"time"
)

type HoldingRecord struct {
	ID                   uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	UserID               uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:ux_holdings_user_symbol,priority:1"`
	Symbol               string    `gorm:"type:text;not null;uniqueIndex:ux_holdings_user_symbol,priority:2"`
	TotalQuantity        int64     `gorm:"not null"`
	ReservedQuantity     int64     `gorm:"not null"`
	AverageBuyPricePaise int64     `gorm:"not null;default:0"`
	Version              int64     `gorm:"not null"`
	CreatedAt            time.Time `gorm:"not null"`
	UpdatedAt            time.Time `gorm:"not null"`
}

func (HoldingRecord) TableName() string { return "holdings" }
func (r HoldingRecord) domain() domain.Holding {
	return domain.Holding{ID: r.ID, UserID: r.UserID, Symbol: r.Symbol, TotalQuantity: r.TotalQuantity, ReservedQuantity: r.ReservedQuantity, AverageBuyPricePaise: r.AverageBuyPricePaise, Version: r.Version, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

type ShareReservationRecord struct {
	OrderID           uuid.UUID                `gorm:"type:uuid;primaryKey"`
	UserID            uuid.UUID                `gorm:"type:uuid;not null;index"`
	Symbol            string                   `gorm:"type:text;not null"`
	InitialQuantity   int64                    `gorm:"not null"`
	ConsumedQuantity  int64                    `gorm:"not null"`
	ReleasedQuantity  int64                    `gorm:"not null"`
	RemainingQuantity int64                    `gorm:"not null"`
	IdempotencyKey    string                   `gorm:"type:text;not null;uniqueIndex"`
	Status            domain.ReservationStatus `gorm:"type:text;not null"`
	CreatedAt         time.Time                `gorm:"not null"`
	UpdatedAt         time.Time                `gorm:"not null"`
}

func (ShareReservationRecord) TableName() string { return "share_reservations" }
func (r ShareReservationRecord) domain() domain.ShareReservation {
	return domain.ShareReservation{OrderID: r.OrderID, UserID: r.UserID, Symbol: r.Symbol, InitialQuantity: r.InitialQuantity, ConsumedQuantity: r.ConsumedQuantity, ReleasedQuantity: r.ReleasedQuantity, RemainingQuantity: r.RemainingQuantity, IdempotencyKey: r.IdempotencyKey, Status: r.Status, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}
func reservationRecord(d domain.ShareReservation) ShareReservationRecord {
	return ShareReservationRecord{OrderID: d.OrderID, UserID: d.UserID, Symbol: d.Symbol, InitialQuantity: d.InitialQuantity, ConsumedQuantity: d.ConsumedQuantity, ReleasedQuantity: d.ReleasedQuantity, RemainingQuantity: d.RemainingQuantity, IdempotencyKey: d.IdempotencyKey, Status: d.Status, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt}
}

type HoldingsLedgerRecord struct {
	ID                    uint64    `gorm:"primaryKey;autoIncrement"`
	UserID                uuid.UUID `gorm:"type:uuid;not null;index:ix_holdings_ledger_user_created,priority:1"`
	Symbol                string    `gorm:"type:text;not null;index:ix_holdings_ledger_symbol_created,priority:1"`
	OrderID               uuid.UUID `gorm:"type:uuid;not null;index:ix_holdings_ledger_order"`
	OperationType         string    `gorm:"type:text;not null"`
	Quantity              int64     `gorm:"not null"`
	TotalQuantityDelta    int64     `gorm:"not null"`
	ReservedQuantityDelta int64     `gorm:"not null"`
	IdempotencyKey        string    `gorm:"type:text;not null;uniqueIndex"`
	CreatedAt             time.Time `gorm:"not null;index:ix_holdings_ledger_user_created,priority:2;index:ix_holdings_ledger_symbol_created,priority:2"`
}

func (HoldingsLedgerRecord) TableName() string { return "holdings_ledger" }
func ledgerRecord(d domain.HoldingsLedger) HoldingsLedgerRecord {
	return HoldingsLedgerRecord{ID: d.ID, UserID: d.UserID, Symbol: d.Symbol, OrderID: d.OrderID, OperationType: d.OperationType, Quantity: d.Quantity, TotalQuantityDelta: d.TotalQuantityDelta, ReservedQuantityDelta: d.ReservedQuantityDelta, IdempotencyKey: d.IdempotencyKey, CreatedAt: d.CreatedAt}
}

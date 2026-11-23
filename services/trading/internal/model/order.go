package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Order represents a user's request to buy or sell an instrument.
type Order struct {
	ID                    uuid.UUID   `gorm:"type:uuid;primaryKey"`
	UserID                uuid.UUID   `gorm:"type:uuid;not null;index;uniqueIndex:uq_orders_user_idempotency,priority:1"`
	IdempotencyKey        string      `gorm:"type:varchar(100);not null;uniqueIndex:uq_orders_user_idempotency,priority:2"`
	RequestHash           string      `gorm:"type:varchar(64);not null"`
	Symbol                string      `gorm:"type:varchar(20);not null;index"`
	Side                  OrderSide   `gorm:"type:varchar(10);not null"`
	Type                  OrderType   `gorm:"type:varchar(10);not null"`
	TimeInForce           TimeInForce `gorm:"type:varchar(3);not null;default:GTC"`
	ExpireAt              *time.Time  `gorm:"type:timestamptz;index"`
	Status                OrderStatus `gorm:"type:varchar(20);not null;index"`
	Quantity              int64       `gorm:"not null"`
	FilledQuantity        int64       `gorm:"not null;default:0"`
	LimitPricePaise       *int64      `gorm:"default:null"`
	AverageFillPricePaise *int64      `gorm:"default:null"`
	ReservedCashPaise     int64       `gorm:"not null;default:0"`
	ReservedQuantity      int64       `gorm:"not null;default:0"`
	RejectCode            *string     `gorm:"type:varchar(100);default:null"`
	CreatedAt             time.Time
	UpdatedAt             time.Time
	AcceptedAt            *time.Time
	ClosedAt              *time.Time
	Version               int64 `gorm:"not null;default:1"`
}

func (o *Order) BeforeCreate(tx *gorm.DB) error {
	if o.ID == uuid.Nil {
		o.ID = uuid.New()
	}

	return nil
}

func (Order) TableName() string {
	return "orders"
}

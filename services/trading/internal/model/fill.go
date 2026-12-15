package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Fill records an executed quantity and its price for an order.
type Fill struct {
	ID                   uuid.UUID  `gorm:"type:uuid;primaryKey"`
	ExecutionID          string     `gorm:"type:varchar(100);not null;uniqueIndex"`
	CanonicalExecutionID *uuid.UUID `gorm:"type:uuid;index"`
	OrderID              uuid.UUID  `gorm:"type:uuid;not null;index"`
	Quantity             int64      `gorm:"not null"`
	PricePaise           int64      `gorm:"not null"`
	ExecutedAt           time.Time  `gorm:"not null"`
	CreatedAt            time.Time
}

func (f *Fill) BeforeCreate(tx *gorm.DB) error {
	if f.ID == uuid.Nil {
		f.ID = uuid.New()
	}

	return nil
}

func (Fill) TableName() string {
	return "fills"
}

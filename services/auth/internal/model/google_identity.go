package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// GoogleIdentity binds Google's stable subject identifier to one TradeCore user.
type GoogleIdentity struct {
	ID        uuid.UUID `gorm:"type:uuid;primaryKey"`
	UserID    uuid.UUID `gorm:"type:uuid;not null;uniqueIndex"`
	Subject   string    `gorm:"not null;uniqueIndex"`
	CreatedAt time.Time
	User      User `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
}

func (i *GoogleIdentity) BeforeCreate(tx *gorm.DB) error {
	if i.ID == uuid.Nil {
		i.ID = uuid.New()
	}
	return nil
}

package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// The base of every price. Its rate and factor are always 1.
const (
	BaseCountry  = "BR"
	BaseCurrency = "BRL"
)

// Country says how the BRL prices become the prices of a country. Rate and
// Factor are fixed point (pricing.Scale); MinPrice (0: none) and RoundTo are in
// the currency's minor unit.
type Country struct {
	Code      string    `gorm:"type:varchar(2);primaryKey" json:"code"`
	Currency  string    `gorm:"size:3;not null" json:"currency"`
	Rate      int64     `gorm:"not null" json:"rate"`
	Factor    int64     `gorm:"not null" json:"factor"`
	MinPrice  int64     `gorm:"not null;default:0" json:"minPrice"`
	RoundTo   int64     `gorm:"not null" json:"roundTo"`
	Active    bool      `gorm:"not null" json:"active"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// PriceChange is one field an administrator changed on the pricing page.
type PriceChange struct {
	ID     string `gorm:"type:char(36);primaryKey" json:"id"`
	UserID string `gorm:"type:char(36);not null;index" json:"userId"`
	// Kind is "service", "addOn" or "country" and TargetID its id or code.
	Kind     string `gorm:"size:10;not null" json:"kind"`
	TargetID string `gorm:"size:60;not null" json:"targetId"`
	// Field is basePrice, rate, factor, minPrice, roundTo, active, created or deleted.
	Field     string    `gorm:"size:20;not null" json:"field"`
	OldValue  string    `gorm:"size:120;not null" json:"oldValue"`
	NewValue  string    `gorm:"size:120;not null" json:"newValue"`
	CreatedAt time.Time `gorm:"index" json:"createdAt"`

	User *User `gorm:"foreignKey:UserID" json:"-"`
}

func (c *PriceChange) BeforeCreate(*gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	return nil
}

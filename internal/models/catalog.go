package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// VehicleMoto is the motorcycle vehicle type.
const VehicleMoto = "moto"

// carOnly lists the catalog entries that make no sense on a motorcycle
// (interior, air conditioning, glass, seats).
var carOnly = map[string]bool{"srv-completa": true, "add-ar": true, "add-vidros": true, "add-bancos": true}

// CarOnly tells whether a service or add-on is refused for motorcycles.
func CarOnly(catalogID string) bool { return carOnly[catalogID] }

// FitsVehicle tells whether a service or add-on can be ordered for a vehicle type.
func FitsVehicle(catalogID, vehicleType string) bool {
	return vehicleType != VehicleMoto || !carOnly[catalogID]
}

// Service is a wash package from the catalog.
type Service struct {
	ID             string    `gorm:"type:varchar(60);primaryKey" json:"id"`
	Name           string    `gorm:"size:120;not null" json:"name"`
	Description    string    `gorm:"size:255" json:"description"`
	DurationMin    int       `gorm:"not null" json:"durationMin"`
	BasePriceCents int64     `gorm:"not null" json:"basePriceCents"`
	Icon           string    `gorm:"size:40;default:'sparkle'" json:"icon"`
	Active         bool      `gorm:"not null;default:true;index" json:"active"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// AddOn is an optional extra that can be added to an order.
type AddOn struct {
	ID         string    `gorm:"type:varchar(60);primaryKey" json:"id"`
	Name       string    `gorm:"size:120;not null" json:"name"`
	PriceCents int64     `gorm:"not null" json:"priceCents"`
	Icon       string    `gorm:"size:40;default:'plus'" json:"icon"`
	Active     bool      `gorm:"not null;default:true;index" json:"active"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Coupon is a percentage discount that can be applied to an order.
type Coupon struct {
	ID        string     `gorm:"type:char(36);primaryKey" json:"id"`
	Code      string     `gorm:"size:40;uniqueIndex;not null" json:"code"`
	Percent   int        `gorm:"not null" json:"percent"`
	Active    bool       `gorm:"not null;default:true;index" json:"active"`
	MaxUses   int        `gorm:"not null;default:0" json:"maxUses"`
	UsedCount int        `gorm:"not null;default:0" json:"usedCount"`
	ExpiresAt *time.Time `json:"expiresAt"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

func (c *Coupon) BeforeCreate(_ *gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	return nil
}

// VehicleMultiplier is the price factor applied per vehicle type.
type VehicleMultiplier struct {
	Type       string    `gorm:"type:varchar(20);primaryKey" json:"type"`
	Multiplier float64   `gorm:"not null" json:"multiplier"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

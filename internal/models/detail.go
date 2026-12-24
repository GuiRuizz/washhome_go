package models

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type DetailShopStatus string

const (
	DetailShopPending  DetailShopStatus = "pending"
	DetailShopApproved DetailShopStatus = "approved"
	DetailShopRejected DetailShopStatus = "rejected"
)

// ServiceDetail is the catalog entry of every car in a detail order. It is not
// sold at a fixed price: the shop quotes each car.
const ServiceDetail = "srv-detalhamento"

// DetailShop is a Washer's detail shop. Only a company with an active CNPJ and
// an accepted CNAE can have one, and an admin approves it before customers
// see it. The legal data comes from the CNPJ lookup, for the admin to check.
type DetailShop struct {
	ID        string `gorm:"type:char(36);primaryKey" json:"id"`
	UserID    string `gorm:"type:char(36);uniqueIndex;not null" json:"userId"`
	CNPJ      string `gorm:"size:14;uniqueIndex;not null" json:"cnpj"`
	BrandName string `gorm:"size:120;not null" json:"brandName"`
	LegalName string `gorm:"size:200;not null" json:"legalName"`
	TradeName string `gorm:"size:200" json:"tradeName"`
	// CNAE is the accepted activity code found in the lookup.
	CNAE         string           `gorm:"size:7;not null" json:"cnae"`
	Street       string           `gorm:"size:160;not null" json:"street"`
	Number       string           `gorm:"size:20;not null" json:"number"`
	District     string           `gorm:"size:80;not null" json:"district"`
	City         string           `gorm:"size:80;not null" json:"city"`
	State        string           `gorm:"size:2;not null" json:"state"`
	Zip          string           `gorm:"size:9;not null" json:"zip"`
	Lat          float64          `json:"lat"`
	Lng          float64          `json:"lng"`
	// When the shop picks cars up: weekday digits (1 = Monday ... 6 = Saturday)
	// and "HH:MM" times, in the customer's time zone.
	OpenDays     string           `gorm:"size:6;not null;default:'123456'" json:"openDays"`
	OpensAt      string           `gorm:"size:5;not null;default:'08:00'" json:"opensAt"`
	ClosesAt     string           `gorm:"size:5;not null;default:'18:00'" json:"closesAt"`
	// Drivers is how many cars the shop picks up at the same time.
	Drivers int `gorm:"not null;default:1" json:"drivers"`
	// Services are the options the customer picks from (polimento,
	// vitrificação...). They have no price: the shop quotes each car.
	Services []string `gorm:"type:text;serializer:json" json:"services"`
	Status       DetailShopStatus `gorm:"size:20;not null;default:'pending';index" json:"status"`
	RejectReason string           `gorm:"size:255" json:"rejectReason"`
	CheckedAt    time.Time        `json:"checkedAt"`
	ReviewedBy   *string          `gorm:"type:char(36)" json:"reviewedBy"`
	ReviewedAt   *time.Time       `json:"reviewedAt"`
	CreatedAt    time.Time        `json:"createdAt"`
	UpdatedAt    time.Time        `json:"updatedAt"`

	User *User `gorm:"foreignKey:UserID" json:"-"`
}

func (s *DetailShop) BeforeCreate(_ *gorm.DB) error {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	return nil
}

// OpenAt reports whether the shop picks cars up at t, already in local time.
func (s DetailShop) OpenAt(t time.Time) bool {
	hm := t.Format("15:04")
	return strings.ContainsRune(s.OpenDays, rune('0'+int(t.Weekday()))) && hm >= s.OpensAt && hm < s.ClosesAt
}

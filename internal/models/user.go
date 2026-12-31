package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Role identifies what a user can do in the API.
type Role string

const (
	RoleCustomer Role = "customer"
	RoleProvider Role = "provider"
	RoleAdmin    Role = "admin"
	// RoleSponsor manages one store seller's products and sales (SellerMember).
	RoleSponsor Role = "sponsor"
)

func (r Role) Valid() bool {
	switch r {
	case RoleCustomer, RoleProvider, RoleAdmin, RoleSponsor:
		return true
	default:
		return false
	}
}

type UserStatus string

const (
	UserStatusActive  UserStatus = "active"
	UserStatusBlocked UserStatus = "blocked"
)

// User is the base account shared by customers and service providers.
type User struct {
	ID            string         `gorm:"type:char(36);primaryKey" json:"id"`
	Name          string         `gorm:"size:120;not null" json:"name"`
	Email         string         `gorm:"size:190;uniqueIndex;not null" json:"email"`
	Phone         string         `gorm:"size:32" json:"phone"`
	PhotoURL      string         `gorm:"size:500" json:"photoUrl"`
	PasswordHash  string         `gorm:"size:255" json:"-"`
	GoogleID      *string        `gorm:"size:64;uniqueIndex" json:"-"`
	EmailVerified bool           `gorm:"not null;default:false" json:"emailVerified"`
	Role          Role           `gorm:"size:20;not null;default:'customer';index" json:"role"`
	Status        UserStatus     `gorm:"size:20;not null;default:'active'" json:"status"`
	TutorialDone  bool           `gorm:"not null;default:false" json:"tutorialDone"`
	CreatedAt     time.Time      `json:"createdAt"`
	UpdatedAt     time.Time      `json:"updatedAt"`
	DeletedAt     gorm.DeletedAt `gorm:"index" json:"-"`

	Provider *ProviderProfile `gorm:"foreignKey:UserID" json:"provider,omitempty"`
}

func (u *User) BeforeCreate(_ *gorm.DB) error {
	if u.ID == "" {
		u.ID = uuid.NewString()
	}
	if u.Role == "" {
		u.Role = RoleCustomer
	}
	if u.Status == "" {
		u.Status = UserStatusActive
	}
	return nil
}

// ProviderProfile extends a user with the data needed to work as a washer.
type ProviderProfile struct {
	ID          string  `gorm:"type:char(36);primaryKey" json:"id"`
	UserID      string  `gorm:"type:char(36);uniqueIndex;not null" json:"userId"`
	Bio         string  `gorm:"size:500" json:"bio"`
	Tools       string  `gorm:"size:255" json:"tools"`
	Rating      float64 `gorm:"not null;default:5" json:"rating"`
	RatingCount int     `gorm:"not null;default:0" json:"ratingCount"`
	Lat         float64 `json:"lat"`
	Lng         float64 `json:"lng"`
	// IsAvailable starts false: a provider turns it on after adding a Pix key.
	IsAvailable            bool   `gorm:"not null;default:false;index" json:"isAvailable"`
	IsVerified             bool   `gorm:"not null;default:false" json:"isVerified"`
	StripeAccountID        string `gorm:"size:64;index" json:"-"`
	StripeOnboarded        bool   `gorm:"not null;default:false" json:"stripeOnboarded"`
	StripeDetailsSubmitted bool   `gorm:"not null;default:false" json:"-"`
	TotalEarningsCents     int64  `gorm:"not null;default:0" json:"totalEarningsCents"`
	// Country is where the provider works; they only see orders from there.
	Country string `gorm:"type:varchar(2);not null;default:'BR'" json:"country"`
	// TotalEarningsCents counts BRL only; other currencies are in the wallet.
	// PixKey receives wallet payouts; in Brazil a provider can't work without one.
	PixKeyType PixKeyType `gorm:"size:10" json:"-"`
	PixKey     string     `gorm:"size:140" json:"-"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`

	User User `gorm:"foreignKey:UserID" json:"-"`
}

func (p *ProviderProfile) BeforeCreate(_ *gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.Rating == 0 {
		p.Rating = 5
	}
	return nil
}

// Vehicle belongs to a customer.
type Vehicle struct {
	ID        string         `gorm:"type:char(36);primaryKey" json:"id"`
	UserID    string         `gorm:"type:char(36);not null;index" json:"userId"`
	Brand     string         `gorm:"size:60;not null" json:"brand"`
	Model     string         `gorm:"size:60;not null" json:"model"`
	Color     string         `gorm:"size:40;not null" json:"color"`
	ColorHex  string         `gorm:"size:7;not null;default:''" json:"colorHex"`
	Plate     string         `gorm:"size:12;not null" json:"plate"`
	Type      string         `gorm:"size:20;not null;default:'hatch'" json:"type"`
	IsPrimary bool           `gorm:"not null;default:false" json:"isPrimary"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

func (v *Vehicle) BeforeCreate(_ *gorm.DB) error {
	if v.ID == "" {
		v.ID = uuid.NewString()
	}
	return nil
}

// Address is a service location saved by a customer.
type Address struct {
	ID               string         `gorm:"type:char(36);primaryKey" json:"id"`
	UserID           string         `gorm:"type:char(36);not null;index" json:"userId"`
	Label            string         `gorm:"size:60;not null" json:"label"`
	Kind             string         `gorm:"size:20;not null;default:'home'" json:"kind"`
	Street           string         `gorm:"size:160;not null" json:"street"`
	Number           string         `gorm:"size:20;not null" json:"number"`
	Complement       string         `gorm:"size:80" json:"complement"`
	District         string         `gorm:"size:80;not null" json:"district"`
	City             string         `gorm:"size:80;not null" json:"city"`
	State            string         `gorm:"size:60;not null" json:"state"`
	Zip              string         `gorm:"size:12;not null;index" json:"zip"`
	// Country decides the price of a wash at this address.
	Country          string         `gorm:"type:varchar(2);not null;default:'BR'" json:"country"`
	Lat              float64        `json:"lat"`
	Lng              float64        `json:"lng"`
	Notes            string         `gorm:"size:255" json:"notes"`
	HasWaterAndPower bool           `gorm:"not null;default:false" json:"hasWaterAndPower"`
	CreatedAt        time.Time      `json:"createdAt"`
	UpdatedAt        time.Time      `json:"updatedAt"`
	DeletedAt        gorm.DeletedAt `gorm:"index" json:"-"`
}

func (a *Address) BeforeCreate(_ *gorm.DB) error {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	return nil
}

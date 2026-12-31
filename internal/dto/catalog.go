package dto

import (
	"time"

	"github.com/washhome/api/internal/models"
)

// ---- Catalog ----

type Service struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	DurationMin int     `json:"durationMin"`
	BasePrice   float64 `json:"basePrice"`
	Icon        string  `json:"icon"`
	CarOnly     bool    `json:"carOnly"`
	// Prices is what the wash costs for each vehicle type, in the catalog
	// currency's minor unit. BasePrice is only for older apps, in BRL.
	Prices map[string]int64 `json:"prices,omitempty"`
}

type AddOn struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Price   float64 `json:"price"`
	Icon    string  `json:"icon"`
	CarOnly bool    `json:"carOnly"`
	// PriceCents is in the catalog currency's minor unit; Price is BRL.
	PriceCents int64 `json:"priceCents"`
}

type CatalogResponse struct {
	Country            string             `json:"country"`
	Currency           string             `json:"currency"`
	Services           []Service          `json:"services"`
	AddOns             []AddOn            `json:"addOns"`
	VehicleMultipliers map[string]float64 `json:"vehicleMultipliers"`
}

// Country is one where washes can be ordered.
type Country struct {
	Code     string `json:"code"`
	Currency string `json:"currency"`
}

type TimeSlot struct {
	Start     time.Time `json:"start"`
	Available bool      `json:"available"`
}

type CouponValidateRequest struct {
	Code string `json:"code" binding:"required,max=40"`
}

// CouponInput creates a coupon (all fields) or switches one on/off (only Active).
type CouponInput struct {
	Code      string     `json:"code" binding:"omitempty,min=3,max=40"`
	Percent   int        `json:"percent" binding:"omitempty,min=1,max=100"`
	MaxUses   int        `json:"maxUses" binding:"gte=0"`
	ExpiresAt *time.Time `json:"expiresAt"`
	Active    *bool      `json:"active"`
}

type CouponResult struct {
	Valid   bool    `json:"valid"`
	Rate    float64 `json:"rate"`
	Message string  `json:"message"`
}

func FromService(s models.Service) Service {
	return Service{
		ID:          s.ID,
		Name:        s.Name,
		Description: s.Description,
		DurationMin: s.DurationMin,
		BasePrice:   CentsToReais(s.BasePriceCents),
		Icon:        s.Icon,
		CarOnly:     models.CarOnly(s.ID),
	}
}

func FromAddOn(a models.AddOn) AddOn {
	return AddOn{ID: a.ID, Name: a.Name, Price: CentsToReais(a.PriceCents), Icon: a.Icon, CarOnly: models.CarOnly(a.ID)}
}

// ---- Vehicles ----

type VehicleRequest struct {
	Brand     string `json:"brand" binding:"required,max=60"`
	Model     string `json:"model" binding:"required,max=60"`
	Color     string `json:"color" binding:"required,max=40"`
	ColorHex  string `json:"colorHex" binding:"omitempty,hexcolor,len=7"`
	Plate     string `json:"plate" binding:"required,max=12"`
	Type      string `json:"type" binding:"required,oneof=hatch sedan suv pickup van moto"`
	IsPrimary bool   `json:"isPrimary"`
}

type Vehicle struct {
	ID        string    `json:"id"`
	Brand     string    `json:"brand"`
	Model     string    `json:"model"`
	Color     string    `json:"color"`
	ColorHex  string    `json:"colorHex"`
	Plate     string    `json:"plate"`
	Type      string    `json:"type"`
	IsPrimary bool      `json:"isPrimary"`
	CreatedAt time.Time `json:"createdAt"`
}

func FromVehicle(v models.Vehicle) Vehicle {
	return Vehicle{
		ID:        v.ID,
		Brand:     v.Brand,
		Model:     v.Model,
		Color:     v.Color,
		ColorHex:  v.ColorHex,
		Plate:     v.Plate,
		Type:      v.Type,
		IsPrimary: v.IsPrimary,
		CreatedAt: v.CreatedAt,
	}
}

// ---- Addresses ----

type AddressRequest struct {
	Label            string  `json:"label" binding:"required,max=60"`
	Kind             string  `json:"kind" binding:"required,oneof=home work other"`
	Street           string  `json:"street" binding:"required,max=160"`
	Number           string  `json:"number" binding:"required,max=20"`
	Complement       string  `json:"complement" binding:"omitempty,max=80"`
	District         string  `json:"district" binding:"omitempty,max=80"`
	City             string  `json:"city" binding:"required,max=80"`
	State            string  `json:"state" binding:"required,max=60"`
	Zip              string  `json:"zip" binding:"required,max=12"`
	// Country is an ISO 3166 code (default BR).
	Country          string  `json:"country" binding:"omitempty,len=2"`
	Lat              float64 `json:"lat" binding:"gte=-90,lte=90"`
	Lng              float64 `json:"lng" binding:"gte=-180,lte=180"`
	Notes            string  `json:"notes" binding:"omitempty,max=255"`
	HasWaterAndPower bool    `json:"hasWaterAndPower"`
}

type Address struct {
	ID               string    `json:"id"`
	Label            string    `json:"label"`
	Kind             string    `json:"kind"`
	Street           string    `json:"street"`
	Number           string    `json:"number"`
	Complement       string    `json:"complement,omitempty"`
	District         string    `json:"district"`
	City             string    `json:"city"`
	State            string    `json:"state"`
	Zip              string    `json:"zip"`
	Country          string    `json:"country"`
	Lat              float64   `json:"lat"`
	Lng              float64   `json:"lng"`
	Notes            string    `json:"notes,omitempty"`
	HasWaterAndPower bool      `json:"hasWaterAndPower"`
	CreatedAt        time.Time `json:"createdAt"`
}

// PlaceSuggestRequest is what the customer typed so far. Session groups the
// searches of one address, for Google's billing.
type PlaceSuggestRequest struct {
	Country string `form:"country" binding:"required,len=2"`
	Query   string `form:"q" binding:"required,min=3,max=120"`
	Kind    string `form:"kind" binding:"required,oneof=postal_code address"`
	Session string `form:"session" binding:"max=36"`
}

type PlaceSuggestion struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Place fills the address form; fields the place does not have are empty.
type Place struct {
	Street   string  `json:"street"`
	Number   string  `json:"number"`
	District string  `json:"district"`
	City     string  `json:"city"`
	State    string  `json:"state"`
	Zip      string  `json:"zip"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
}

type CepInfo struct {
	Street   string `json:"street"`
	District string `json:"district"`
	City     string `json:"city"`
	State    string `json:"state"`
	Zip      string `json:"zip"`
}

func FromAddress(a models.Address) Address {
	return Address{
		ID:               a.ID,
		Label:            a.Label,
		Kind:             a.Kind,
		Street:           a.Street,
		Number:           a.Number,
		Complement:       a.Complement,
		District:         a.District,
		City:             a.City,
		State:            a.State,
		Zip:              a.Zip,
		Country:          a.Country,
		Lat:              a.Lat,
		Lng:              a.Lng,
		Notes:            a.Notes,
		HasWaterAndPower: a.HasWaterAndPower,
		CreatedAt:        a.CreatedAt,
	}
}

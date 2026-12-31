package dto

import "time"

// The pricing page. Rate and Factor are decimal texts ("0.20"), so they never
// go through a float; every price is in the currency's minor unit.

type PricingCountry struct {
	Code     string `json:"code"`
	Currency string `json:"currency"`
	Decimals int    `json:"decimals"`
	Rate     string `json:"rate"`
	Factor   string `json:"factor"`
	MinPrice int64  `json:"minPrice"`
	RoundTo  int64  `json:"roundTo"`
	Active   bool   `json:"active"`
	// StripeAccepted is null when Stripe could not be asked.
	StripeAccepted *bool `json:"stripeAccepted"`
}

type PricingItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// BasePriceCents is in BRL.
	BasePriceCents int64 `json:"basePriceCents"`
	Active         bool  `json:"active"`
}

// CountryPrices is what customers of a country pay.
type CountryPrices struct {
	Country  string                      `json:"country"`
	Currency string                      `json:"currency"`
	Services map[string]map[string]int64 `json:"services"` // service id -> vehicle type -> price
	AddOns   map[string]int64            `json:"addOns"`
}

type Pricing struct {
	// Version identifies what is saved; send it back to save.
	Version   string           `json:"version"`
	Services  []PricingItem    `json:"services"`
	AddOns    []PricingItem    `json:"addOns"`
	Countries []PricingCountry `json:"countries"`
	Prices    []CountryPrices  `json:"prices"`
}

type PricingItemInput struct {
	ID             string `json:"id" binding:"required"`
	BasePriceCents int64  `json:"basePriceCents" binding:"gte=1,lte=10000000"`
}

type PricingCountryInput struct {
	Code     string `json:"code" binding:"required,len=2"`
	Currency string `json:"currency" binding:"omitempty,len=3"`
	Rate     string `json:"rate" binding:"required,max=16"`
	Factor   string `json:"factor" binding:"required,max=16"`
	MinPrice int64  `json:"minPrice" binding:"gte=0,lte=10000000000"`
	RoundTo  int64  `json:"roundTo" binding:"gte=1,lte=1000000000"`
}

// PricingInput is what the page edits. What it leaves out stays as it is.
type PricingInput struct {
	Version   string                `json:"version"`
	Services  []PricingItemInput    `json:"services" binding:"dive"`
	AddOns    []PricingItemInput    `json:"addOns" binding:"dive"`
	Countries []PricingCountryInput `json:"countries" binding:"dive"`
	// ConfirmLargeChange is the extra confirmation for a price that changes by
	// more than 30%.
	ConfirmLargeChange bool `json:"confirmLargeChange"`
}

// PricePreviewChange is a service or add-on whose price changes in a country.
// VehicleType is the one with the largest change (empty for add-ons).
type PricePreviewChange struct {
	Country     string `json:"country"`
	Currency    string `json:"currency"`
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	VehicleType string `json:"vehicleType,omitempty"`
	Before      int64  `json:"before"`
	After       int64  `json:"after"`
	Large       bool   `json:"large"`
}

type PricingPreview struct {
	Prices  []CountryPrices      `json:"prices"`
	Changes []PricePreviewChange `json:"changes"`
}

type CountryActiveInput struct {
	Active *bool `json:"active" binding:"required"`
}

type PriceChange struct {
	ID        string    `json:"id"`
	UserName  string    `json:"userName"`
	Kind      string    `json:"kind"`
	TargetID  string    `json:"targetId"`
	Field     string    `json:"field"`
	OldValue  string    `json:"oldValue"`
	NewValue  string    `json:"newValue"`
	CreatedAt time.Time `json:"createdAt"`
}

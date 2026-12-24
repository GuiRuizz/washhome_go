package dto

import (
	"time"

	"github.com/washhome/api/internal/models"
)

// DetailShopRequest opens (or, while not approved, corrects) a Washer's
// detail shop. The CNPJ is looked up before the shop is saved.
type DetailShopRequest struct {
	CNPJ      string  `json:"cnpj" binding:"required,max=18"`
	BrandName string  `json:"brandName" binding:"required,min=2,max=120"`
	Street    string  `json:"street" binding:"required,max=160"`
	Number    string  `json:"number" binding:"required,max=20"`
	District  string  `json:"district" binding:"required,max=80"`
	City      string  `json:"city" binding:"required,max=80"`
	State     string  `json:"state" binding:"required,len=2"`
	Zip       string  `json:"zip" binding:"required,max=9"`
	Lat       float64 `json:"lat" binding:"omitempty,gte=-90,lte=90"`
	Lng       float64 `json:"lng" binding:"omitempty,gte=-180,lte=180"`
	ShopSettings
}

// ShopSettings is how the shop works: when it picks cars up, how many at a
// time and what it offers. The shop changes it at any time, approved or not:
// the admin does not check it.
type ShopSettings struct {
	// OpenDays holds weekday digits, 1 = Monday ... 6 = Saturday.
	OpenDays string `json:"openDays" binding:"required,min=1,max=6"`
	OpensAt  string `json:"opensAt" binding:"required,len=5"`
	ClosesAt string `json:"closesAt" binding:"required,len=5"`
	Drivers  int    `json:"drivers" binding:"required,gte=1,lte=20"`
	Services []string `json:"services" binding:"required,min=1,max=20,dive,min=2,max=60"`
}

type ReviewDetailShopRequest struct {
	Approve *bool  `json:"approve" binding:"required"`
	Reason  string `json:"reason" binding:"omitempty,max=255"`
}

// DetailShop is the full shop, for its owner and for admins.
type DetailShop struct {
	ID           string                  `json:"id"`
	CNPJ         string                  `json:"cnpj"`
	BrandName    string                  `json:"brandName"`
	LegalName    string                  `json:"legalName"`
	TradeName    string                  `json:"tradeName,omitempty"`
	CNAE         string                  `json:"cnae"`
	Street       string                  `json:"street"`
	Number       string                  `json:"number"`
	District     string                  `json:"district"`
	City         string                  `json:"city"`
	State        string                  `json:"state"`
	Zip          string                  `json:"zip"`
	Lat          float64                 `json:"lat"`
	Lng          float64                 `json:"lng"`
	OpenDays     string                  `json:"openDays"`
	OpensAt      string                  `json:"opensAt"`
	ClosesAt     string                  `json:"closesAt"`
	Drivers      int                     `json:"drivers"`
	Services     []string                `json:"services"`
	Status       models.DetailShopStatus `json:"status"`
	RejectReason string                  `json:"rejectReason,omitempty"`
	CheckedAt    time.Time               `json:"checkedAt"`
	ReviewedAt   *time.Time              `json:"reviewedAt,omitempty"`
	CreatedAt    time.Time               `json:"createdAt"`
	// Owner goes only to admins.
	Owner *Customer `json:"owner,omitempty"`
}

func FromDetailShop(s models.DetailShop) DetailShop {
	return DetailShop{
		ID: s.ID, CNPJ: s.CNPJ, BrandName: s.BrandName, LegalName: s.LegalName, TradeName: s.TradeName,
		CNAE: s.CNAE, Street: s.Street, Number: s.Number, District: s.District, City: s.City,
		State: s.State, Zip: s.Zip, Lat: s.Lat, Lng: s.Lng,
		OpenDays: s.OpenDays, OpensAt: s.OpensAt, ClosesAt: s.ClosesAt, Drivers: s.Drivers, Services: s.Services, Status: s.Status,
		RejectReason: s.RejectReason, CheckedAt: s.CheckedAt, ReviewedAt: s.ReviewedAt, CreatedAt: s.CreatedAt,
	}
}

// DetailShopCard is what customers see when choosing a shop.
type DetailShopCard struct {
	ID          string   `json:"id"`
	BrandName   string   `json:"brandName"`
	District    string   `json:"district"`
	City        string   `json:"city"`
	State       string   `json:"state"`
	PhotoURL    string   `json:"photoUrl,omitempty"`
	Rating      float64  `json:"rating"`
	RatingCount int      `json:"ratingCount"`
	DistanceKm  *float64 `json:"distanceKm,omitempty"`
	Services    []string `json:"services"`
}

func FromDetailShopCard(s models.DetailShop) DetailShopCard {
	card := DetailShopCard{ID: s.ID, BrandName: s.BrandName, District: s.District, City: s.City, State: s.State, Services: s.Services}
	if s.User != nil {
		card.PhotoURL = s.User.PhotoURL
		if s.User.Provider != nil {
			card.Rating, card.RatingCount = s.User.Provider.Rating, s.User.Provider.RatingCount
		}
	}
	return card
}

// CreateDetailOrderRequest asks the chosen shop for a quote for 1 to 5 cars.
// Nothing is charged until the customer approves (pays) the quote.
type CreateDetailOrderRequest struct {
	ShopID    string              `json:"shopId" binding:"required,max=36"`
	Items     []DetailItemRequest `json:"items" binding:"required,min=1,max=5,dive"`
	AddressID string              `json:"addressId" binding:"required"`
	// PickupAt is when the shop should pick the car(s) up.
	PickupAt      FlexibleTime         `json:"pickupAt"`
	TimeZone      string               `json:"timeZone" binding:"omitempty,max=64"`
	PaymentMethod models.PaymentMethod `json:"paymentMethod" binding:"required,oneof=pix creditCard"`
	CouponCode    string               `json:"couponCode" binding:"omitempty,max=40"`
	// Services are picked from the shop's options; Notes adds details.
	Services       []string `json:"services" binding:"required,min=1,max=20,dive,max=60"`
	Notes          string   `json:"notes" binding:"omitempty,max=500"`
	IdempotencyKey string `json:"-"`
}

// DetailItemRequest is one car and the catalog add-ons the customer wants on
// it. The add-ons have no price of their own: the shop quotes them with the car.
type DetailItemRequest struct {
	VehicleID string   `json:"vehicleId" binding:"required,max=36"`
	AddOnIDs  []string `json:"addOnIds" binding:"max=10,dive,max=60"`
}

// QuoteItem is what the Washer wants to receive for one car, in cents; the
// customer's price adds the platform fee on top.
type QuoteItem struct {
	ItemID      string `json:"itemId" binding:"required,max=36"`
	AmountCents int64  `json:"amountCents" binding:"required,gt=0,lte=10000000"`
}

type QuoteRequest struct {
	Items []QuoteItem `json:"items" binding:"required,min=1,max=5,dive"`
	Notes string      `json:"notes" binding:"required,min=3,max=1000"`
	// Days until the car is back.
	Days int `json:"days" binding:"required,gte=1,lte=60"`
}

type DeclineOrderRequest struct {
	Reason string `json:"reason" binding:"required,min=3,max=255"`
}

package dto

import (
	"fmt"
	"time"

	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/pricing"
)

// OrderItemRequest is one car of a new order and the service chosen for it.
type OrderItemRequest struct {
	VehicleID string   `json:"vehicleId" binding:"required"`
	ServiceID string   `json:"serviceId" binding:"required"`
	AddOnIDs  []string `json:"addOnIds" binding:"omitempty,max=10,dive,max=60"`
}

type CreateOrderRequest struct {
	// Items lists the cars (1 to 5). Without items, VehicleID/ServiceID/AddOnIDs
	// describe a single car, as older clients send.
	Items     []OrderItemRequest `json:"items" binding:"omitempty,max=5,dive"`
	VehicleID string             `json:"vehicleId"`
	AddressID string             `json:"addressId" binding:"required"`
	ServiceID string             `json:"serviceId"`
	AddOnIDs  []string           `json:"addOnIds" binding:"omitempty,dive,max=60"`
	// Kind "on_demand" asks for a wash now; ScheduledAt is then ignored.
	Kind        models.OrderKind `json:"kind" binding:"omitempty,oneof=scheduled on_demand"`
	ScheduledAt FlexibleTime     `json:"scheduledAt"`
	// TimeZone is the customer's IANA zone (default America/Sao_Paulo).
	TimeZone      string               `json:"timeZone" binding:"omitempty,max=64"`
	PaymentMethod models.PaymentMethod `json:"paymentMethod" binding:"required,oneof=pix creditCard cash"`
	CouponCode    string               `json:"couponCode" binding:"omitempty,max=40"`
	Notes         string               `json:"notes" binding:"omitempty,max=500"`
	// The total the customer saw, in minor units, and its currency. It is never
	// used as the price: it only tells whether the price changed meanwhile.
	ExpectedTotalCents *int64 `json:"expectedTotalCents"`
	ExpectedCurrency   string `json:"expectedCurrency" binding:"omitempty,len=3"`
	// From the Idempotency-Key header.
	IdempotencyKey string `json:"-"`
}

// OrderQuoteRequest prices an order without creating it.
type OrderQuoteRequest struct {
	Items      []OrderItemRequest `json:"items" binding:"required,min=1,max=5,dive"`
	AddressID  string             `json:"addressId" binding:"required"`
	CouponCode string             `json:"couponCode" binding:"omitempty,max=40"`
}

// OrderQuote is in the currency's minor unit; Items follows the request.
type OrderQuote struct {
	Country       string  `json:"country"`
	Currency      string  `json:"currency"`
	Items         []int64 `json:"items"`
	SubtotalCents int64   `json:"subtotalCents"`
	DiscountCents int64   `json:"discountCents"`
	TotalCents    int64   `json:"totalCents"`
}

type OrderAddOn struct {
	ID      string  `json:"id"`
	AddOnID string  `json:"addOnId"`
	Name    string  `json:"name"`
	Price   float64 `json:"price"`
}

type Review struct {
	OrderID string   `json:"orderId"`
	Rating  int      `json:"rating"`
	Tags    []string `json:"tags"`
	Comment string   `json:"comment"`
}

type ReviewRequest struct {
	Rating  int      `json:"rating" binding:"required,gte=1,lte=5"`
	Tags    []string `json:"tags" binding:"omitempty,max=10,dive,max=40"`
	Comment string   `json:"comment" binding:"omitempty,max=500"`
}

type Order struct {
	ID                 string               `json:"id"`
	CustomerID         string               `json:"customerId"`
	Vehicle            *Vehicle             `json:"vehicle"`
	Service            *Service             `json:"service"`
	AddOns             []OrderAddOn         `json:"addOns"`
	Address            *Address             `json:"address"`
	ScheduledAt        time.Time            `json:"scheduledAt"`
	Price              float64              `json:"price"`
	Discount           float64              `json:"discount"`
	Total              float64              `json:"total"`
	PriceCents         int64                `json:"priceCents"`
	DiscountCents      int64                `json:"discountCents"`
	TotalCents         int64                `json:"totalCents"`
	Country            string               `json:"country"`
	Currency           string               `json:"currency"`
	PaymentMethod      models.PaymentMethod `json:"paymentMethod"`
	PaymentStatus      models.PaymentState  `json:"paymentStatus"`
	Status             models.OrderStatus   `json:"status"`
	Kind               models.OrderKind     `json:"kind"`
	RespondBy          *time.Time           `json:"respondBy,omitempty"`
	Photos             []ServicePhoto       `json:"photos"`
	Items              []OrderItem          `json:"items"`
	Washer             *Provider            `json:"washer,omitempty"`
	ProviderLat        float64              `json:"providerLat,omitempty"`
	ProviderLng        float64              `json:"providerLng,omitempty"`
	CreatedAt          time.Time            `json:"createdAt"`
	CouponCode         *string              `json:"couponCode,omitempty"`
	Notes              string               `json:"notes,omitempty"`
	DetailServices     []string             `json:"detailServices,omitempty"`
	AcceptedAt         *time.Time           `json:"acceptedAt,omitempty"`
	StartedAt          *time.Time           `json:"startedAt,omitempty"`
	CompletedAt        *time.Time           `json:"completedAt,omitempty"`
	CancelledAt        *time.Time           `json:"cancelledAt,omitempty"`
	CancellationReason string               `json:"cancellationReason,omitempty"`
	Review             *Review              `json:"review,omitempty"`
	Payment            *Payment             `json:"payment,omitempty"`
	Customer           *Customer            `json:"customer,omitempty"`

	// Completion: the code goes only to the customer, once the wash is under way;
	// attempts, lock and the latest dispute go to the Washer and admins.
	CompletionCode         string             `json:"completionCode,omitempty"`
	CompletionAttemptsLeft *int               `json:"completionAttemptsLeft,omitempty"`
	CompletionDispute      *CompletionDispute `json:"completionDispute,omitempty"`

	// Earnings is the Washer's share; only Washers get it, in place of the prices.
	Earnings      float64 `json:"earnings,omitempty"`
	EarningsCents int64   `json:"earningsCents,omitempty"`
	// HasCoupon tells the Washer the customer's coupon lowers their share.
	HasCoupon bool `json:"hasCoupon,omitempty"`

	// Detail orders: the shop, its quote (valid until RespondBy while
	// "quoted") and when the customer asked for the car back.
	Shop              *DetailShopCard `json:"shop,omitempty"`
	QuoteNotes        string          `json:"quoteNotes,omitempty"`
	QuoteDays         int             `json:"quoteDays,omitempty"`
	QuotedAt          *time.Time      `json:"quotedAt,omitempty"`
	ReturnRequestedAt *time.Time      `json:"returnRequestedAt,omitempty"`
}

// ForWasher swaps what the customer pays (prices, coupon, payment) for the
// Washer's share: the platform fee is never shown to Washers.
func (o *Order) ForWasher(earningsCents int64) {
	o.Price, o.Discount, o.Total = 0, 0, 0
	o.PriceCents, o.DiscountCents, o.TotalCents = 0, 0, 0
	o.HasCoupon = o.CouponCode != nil
	o.CouponCode, o.Payment = nil, nil
	for i := range o.Items {
		o.Items[i].Price, o.Items[i].PriceCents = 0, 0
		for j := range o.Items[i].AddOns {
			o.Items[i].AddOns[j].Price = 0
		}
	}
	for i := range o.AddOns {
		o.AddOns[i].Price = 0
	}
	if o.Service != nil {
		o.Service.BasePrice = 0
	}
	for i := range o.Items {
		if o.Items[i].Service != nil {
			o.Items[i].Service.BasePrice = 0
		}
	}
	o.Earnings, o.EarningsCents = pricing.Major(earningsCents, o.Currency), earningsCents
}

// OrderItem is one car of an order with its price (before the coupon).
type OrderItem struct {
	ID         string       `json:"id"`
	Vehicle    *Vehicle     `json:"vehicle"`
	Service    *Service     `json:"service"`
	AddOns     []OrderAddOn `json:"addOns"`
	Price      float64      `json:"price"`
	PriceCents int64        `json:"priceCents"`
}

// ServicePhoto is a before/after photo; URL is an API path (relative to
// /api/v1) that requires the session.
type ServicePhoto struct {
	ID          string            `json:"id"`
	Stage       models.PhotoStage `json:"stage"`
	OrderItemID *string           `json:"orderItemId,omitempty"`
	UploaderID  string            `json:"uploaderId"`
	URL         string            `json:"url"`
	CreatedAt   time.Time         `json:"createdAt"`
}

type UpdateOrderStatusRequest struct {
	Status models.OrderStatus `json:"status" binding:"required"`
}

type ProviderLocationRequest struct {
	Lat float64 `json:"lat" binding:"required,gte=-90,lte=90"`
	Lng float64 `json:"lng" binding:"required,gte=-180,lte=180"`
}

type CancelOrderRequest struct {
	Reason string `json:"reason" binding:"omitempty,max=255"`
}

func FromOrder(o models.Order) Order {
	out := Order{
		ID:                 o.ID,
		CustomerID:         o.CustomerID,
		ScheduledAt:        o.ScheduledAt,
		Price:              pricing.Major(o.PriceCents, o.Currency),
		Discount:           pricing.Major(o.DiscountCents, o.Currency),
		Total:              pricing.Major(o.TotalCents, o.Currency),
		PriceCents:         o.PriceCents,
		DiscountCents:      o.DiscountCents,
		TotalCents:         o.TotalCents,
		Country:            o.Country,
		Currency:           o.Currency,
		PaymentMethod:      o.PaymentMethod,
		PaymentStatus:      o.PaymentStatus,
		Status:             o.Status,
		Kind:               o.Kind,
		RespondBy:          o.RespondBy,
		Photos:             make([]ServicePhoto, len(o.Photos)),
		Items:              make([]OrderItem, len(o.Items)),
		ProviderLat:        o.ProviderLat,
		ProviderLng:        o.ProviderLng,
		CreatedAt:          o.CreatedAt,
		CouponCode:         o.CouponCode,
		Notes:              o.Notes,
		DetailServices:     o.DetailServices,
		AcceptedAt:         o.AcceptedAt,
		StartedAt:          o.StartedAt,
		CompletedAt:        o.CompletedAt,
		CancelledAt:        o.CancelledAt,
		CancellationReason: o.CancellationReason,
		AddOns:             []OrderAddOn{},
		QuoteNotes:         o.QuoteNotes,
		QuoteDays:          o.QuoteDays,
		QuotedAt:           o.QuotedAt,
		ReturnRequestedAt:  o.ReturnRequestedAt,
	}
	if o.Shop != nil {
		shop := FromDetailShopCard(*o.Shop)
		out.Shop = &shop
	}

	for i, it := range o.Items {
		item := OrderItem{ID: it.ID, Price: pricing.Major(it.PriceCents, o.Currency), PriceCents: it.PriceCents, AddOns: fromOrderAddOns(it.AddOns, o.Currency)}
		if it.Vehicle != nil {
			v := FromVehicle(*it.Vehicle)
			item.Vehicle = &v
		}
		if it.Service != nil {
			sv := FromService(*it.Service)
			item.Service = &sv
		}
		out.Items[i] = item
	}
	for i, p := range o.Photos {
		out.Photos[i] = ServicePhoto{
			ID:          p.ID,
			Stage:       p.Stage,
			OrderItemID: p.OrderItemID,
			UploaderID:  p.UploaderID,
			URL:         fmt.Sprintf("orders/%s/photos/%s", o.ID, p.ID),
			CreatedAt:   p.CreatedAt,
		}
	}
	if o.Vehicle != nil {
		v := FromVehicle(*o.Vehicle)
		out.Vehicle = &v
	}
	if o.Service != nil {
		s := FromService(*o.Service)
		out.Service = &s
	}
	if o.Address != nil {
		a := FromAddress(*o.Address)
		out.Address = &a
	}
	out.AddOns = fromOrderAddOns(o.AddOns, o.Currency)
	if o.Provider != nil {
		w := Provider{
			ID:       o.Provider.ID,
			Name:     o.Provider.Name,
			PhotoURL: o.Provider.PhotoURL,
			Phone:    o.Provider.Phone,
		}
		if o.Provider.Provider != nil {
			w = FromProvider(*o.Provider.Provider, *o.Provider)
		}
		out.Washer = &w
	}
	if o.Review != nil {
		out.Review = &Review{
			OrderID: o.Review.OrderID,
			Rating:  o.Review.Rating,
			Tags:    o.Review.Tags,
			Comment: o.Review.Comment,
		}
	}
	if o.Payment != nil {
		p := FromPayment(*o.Payment)
		out.Payment = &p
	}
	return out
}

func fromOrderAddOns(addOns []models.OrderAddOn, currency string) []OrderAddOn {
	out := make([]OrderAddOn, 0, len(addOns))
	for _, addOn := range addOns {
		out = append(out, OrderAddOn{
			ID:      addOn.ID,
			AddOnID: addOn.AddOnID,
			Name:    addOn.Name,
			Price:   pricing.Major(addOn.PriceCents, currency),
		})
	}
	return out
}

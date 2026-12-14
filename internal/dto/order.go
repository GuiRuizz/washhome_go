package dto

import (
	"fmt"
	"time"

	"github.com/washhome/api/internal/models"
)

type CreateOrderRequest struct {
	VehicleID string   `json:"vehicleId" binding:"required"`
	AddressID string   `json:"addressId" binding:"required"`
	ServiceID string   `json:"serviceId" binding:"required"`
	AddOnIDs  []string `json:"addOnIds" binding:"omitempty,dive,max=60"`
	// Kind "on_demand" asks for a wash now; ScheduledAt is then ignored.
	Kind        models.OrderKind `json:"kind" binding:"omitempty,oneof=scheduled on_demand"`
	ScheduledAt FlexibleTime     `json:"scheduledAt"`
	// TimeZone is the customer's IANA zone (default America/Sao_Paulo).
	TimeZone      string               `json:"timeZone" binding:"omitempty,max=64"`
	PaymentMethod models.PaymentMethod `json:"paymentMethod" binding:"required,oneof=pix creditCard cash"`
	CouponCode    string               `json:"couponCode" binding:"omitempty,max=40"`
	Notes         string               `json:"notes" binding:"omitempty,max=500"`
	// From the Idempotency-Key header.
	IdempotencyKey string `json:"-"`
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
	PaymentMethod      models.PaymentMethod `json:"paymentMethod"`
	PaymentStatus      models.PaymentState  `json:"paymentStatus"`
	Status             models.OrderStatus   `json:"status"`
	Kind               models.OrderKind     `json:"kind"`
	RespondBy          *time.Time           `json:"respondBy,omitempty"`
	Photos             []ServicePhoto       `json:"photos"`
	Washer             *Provider            `json:"washer,omitempty"`
	ProviderLat        float64              `json:"providerLat,omitempty"`
	ProviderLng        float64              `json:"providerLng,omitempty"`
	CreatedAt          time.Time            `json:"createdAt"`
	CouponCode         *string              `json:"couponCode,omitempty"`
	Notes              string               `json:"notes,omitempty"`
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
}

// ServicePhoto is a before/after photo; URL is an API path (relative to
// /api/v1) that requires the session.
type ServicePhoto struct {
	ID         string            `json:"id"`
	Stage      models.PhotoStage `json:"stage"`
	UploaderID string            `json:"uploaderId"`
	URL        string            `json:"url"`
	CreatedAt  time.Time         `json:"createdAt"`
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
		Price:              CentsToReais(o.PriceCents),
		Discount:           CentsToReais(o.DiscountCents),
		Total:              CentsToReais(o.TotalCents),
		PriceCents:         o.PriceCents,
		DiscountCents:      o.DiscountCents,
		TotalCents:         o.TotalCents,
		PaymentMethod:      o.PaymentMethod,
		PaymentStatus:      o.PaymentStatus,
		Status:             o.Status,
		Kind:               o.Kind,
		RespondBy:          o.RespondBy,
		Photos:             make([]ServicePhoto, len(o.Photos)),
		ProviderLat:        o.ProviderLat,
		ProviderLng:        o.ProviderLng,
		CreatedAt:          o.CreatedAt,
		CouponCode:         o.CouponCode,
		Notes:              o.Notes,
		AcceptedAt:         o.AcceptedAt,
		StartedAt:          o.StartedAt,
		CompletedAt:        o.CompletedAt,
		CancelledAt:        o.CancelledAt,
		CancellationReason: o.CancellationReason,
		AddOns:             []OrderAddOn{},
	}

	for i, p := range o.Photos {
		out.Photos[i] = ServicePhoto{
			ID:         p.ID,
			Stage:      p.Stage,
			UploaderID: p.UploaderID,
			URL:        fmt.Sprintf("orders/%s/photos/%s", o.ID, p.ID),
			CreatedAt:  p.CreatedAt,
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
	for _, addOn := range o.AddOns {
		out.AddOns = append(out.AddOns, OrderAddOn{
			ID:      addOn.ID,
			AddOnID: addOn.AddOnID,
			Name:    addOn.Name,
			Price:   CentsToReais(addOn.PriceCents),
		})
	}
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

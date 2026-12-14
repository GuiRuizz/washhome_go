package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type OrderStatus string

const (
	OrderRequested OrderStatus = "requested"
	OrderAccepted  OrderStatus = "accepted"
	OrderOnTheWay  OrderStatus = "onTheWay"
	OrderArrived   OrderStatus = "arrived"
	OrderWashing   OrderStatus = "washing"
	OrderCompleted OrderStatus = "completed"
	OrderCancelled OrderStatus = "cancelled"
	// OrderExpired: an on-demand request nobody accepted (or paid) in time.
	OrderExpired OrderStatus = "expired"
)

type OrderKind string

const (
	OrderScheduled OrderKind = "scheduled"
	OrderOnDemand  OrderKind = "on_demand"
)

var orderProgression = []OrderStatus{
	OrderRequested,
	OrderAccepted,
	OrderOnTheWay,
	OrderArrived,
	OrderWashing,
	OrderCompleted,
}

// Valid reports whether s is a known order status.
func (s OrderStatus) Valid() bool {
	for _, v := range orderProgression {
		if v == s {
			return true
		}
	}
	return s == OrderCancelled || s == OrderExpired
}

// Next returns the next status in the happy path.
func (s OrderStatus) Next() (OrderStatus, bool) {
	for i, v := range orderProgression {
		if v == s && i < len(orderProgression)-1 {
			return orderProgression[i+1], true
		}
	}
	return "", false
}

func (s OrderStatus) IsActive() bool {
	switch s {
	case OrderRequested, OrderAccepted, OrderOnTheWay, OrderArrived, OrderWashing:
		return true
	default:
		return false
	}
}

type PaymentMethod string

const (
	PaymentMethodPix        PaymentMethod = "pix"
	PaymentMethodCreditCard PaymentMethod = "creditCard"
	PaymentMethodCash       PaymentMethod = "cash"
)

func (m PaymentMethod) Valid() bool {
	switch m {
	case PaymentMethodPix, PaymentMethodCreditCard, PaymentMethodCash:
		return true
	default:
		return false
	}
}

type PaymentState string

const (
	PaymentPending        PaymentState = "pending"
	PaymentRequiresAction PaymentState = "requires_action"
	PaymentProcessing     PaymentState = "processing"
	PaymentPaid           PaymentState = "paid"
	PaymentFailed         PaymentState = "failed"
	PaymentCancelled      PaymentState = "cancelled"
	PaymentRefunded       PaymentState = "refunded"
)

// Order is a wash booking made by a customer.
type Order struct {
	ID         string `gorm:"type:varchar(24);primaryKey" json:"id"`
	CustomerID string `gorm:"type:char(36);not null;index" json:"customerId"`
	// IdempotencyKey is the client's Idempotency-Key: a retried create returns this order.
	IdempotencyKey *string   `gorm:"size:64;uniqueIndex" json:"-"`
	ProviderID     *string   `gorm:"type:char(36);index" json:"providerId"`
	VehicleID      string    `gorm:"type:char(36);not null" json:"vehicleId"`
	AddressID      string    `gorm:"type:char(36);not null" json:"addressId"`
	ServiceID      string    `gorm:"type:varchar(60);not null" json:"serviceId"`
	Kind           OrderKind `gorm:"size:20;not null;default:'scheduled'" json:"kind"`
	// RespondBy is when a still-unaccepted order expires (stored in UTC, set once
	// at creation; an on-demand order restarts its 5 minutes when it is paid).
	RespondBy          *time.Time    `gorm:"index" json:"respondBy"`
	Status             OrderStatus   `gorm:"size:20;not null;default:'requested';index" json:"status"`
	PaymentMethod      PaymentMethod `gorm:"size:20;not null" json:"paymentMethod"`
	PaymentStatus      PaymentState  `gorm:"size:24;not null;default:'pending';index" json:"paymentStatus"`
	ScheduledAt        time.Time     `gorm:"not null;index" json:"scheduledAt"`
	PriceCents         int64         `gorm:"not null" json:"priceCents"`
	DiscountCents      int64         `gorm:"not null;default:0" json:"discountCents"`
	TotalCents         int64         `gorm:"not null" json:"totalCents"`
	CouponCode         *string       `gorm:"size:40" json:"couponCode"`
	Notes              string        `gorm:"size:500" json:"notes"`
	ProviderLat        float64       `json:"providerLat"`
	ProviderLng        float64       `json:"providerLng"`
	AcceptedAt         *time.Time    `json:"acceptedAt"`
	StartedAt          *time.Time    `json:"startedAt"`
	CompletedAt        *time.Time    `json:"completedAt"`
	CancelledAt        *time.Time    `json:"cancelledAt"`
	CancellationReason string        `gorm:"size:255" json:"cancellationReason"`
	// CompletionCode is shown only to the customer, who hands it to the Washer
	// at the end of the service; the Washer needs it to complete the order.
	CompletionCode     string    `gorm:"size:6" json:"-"`
	CompletionAttempts int       `gorm:"not null;default:0" json:"-"`
	CreatedAt          time.Time `json:"createdAt"`
	UpdatedAt          time.Time `json:"updatedAt"`

	Vehicle  *Vehicle     `gorm:"foreignKey:VehicleID" json:"vehicle,omitempty"`
	Address  *Address     `gorm:"foreignKey:AddressID" json:"address,omitempty"`
	Service  *Service     `gorm:"foreignKey:ServiceID" json:"service,omitempty"`
	Customer *User        `gorm:"foreignKey:CustomerID" json:"customer,omitempty"`
	Provider *User        `gorm:"foreignKey:ProviderID" json:"provider,omitempty"`
	AddOns   []OrderAddOn `gorm:"foreignKey:OrderID" json:"addOns"`
	// Items are the cars of the order; VehicleID/ServiceID mirror the first one.
	Items   []OrderItem    `gorm:"foreignKey:OrderID" json:"items"`
	Payment *Payment       `gorm:"foreignKey:OrderID" json:"payment,omitempty"`
	Review  *Review        `gorm:"foreignKey:OrderID" json:"review,omitempty"`
	Photos  []ServicePhoto `gorm:"foreignKey:OrderID" json:"photos,omitempty"`
}

// MaxOrderItems is how many cars one order may have.
const MaxOrderItems = 5

// OrderItem is one car of an order with its own service, add-ons and price
// (service base x vehicle-type multiplier + add-ons, before the coupon).
type OrderItem struct {
	ID          string    `gorm:"type:char(36);primaryKey" json:"id"`
	OrderID     string    `gorm:"type:varchar(24);not null;index" json:"orderId"`
	Position    int       `gorm:"not null;default:0" json:"position"`
	VehicleID   string    `gorm:"type:char(36);not null" json:"vehicleId"`
	ServiceID   string    `gorm:"type:varchar(60);not null" json:"serviceId"`
	VehicleType string    `gorm:"size:20;not null" json:"vehicleType"`
	PriceCents  int64     `gorm:"not null" json:"priceCents"`
	CreatedAt   time.Time `json:"createdAt"`

	Vehicle *Vehicle     `gorm:"foreignKey:VehicleID" json:"vehicle,omitempty"`
	Service *Service     `gorm:"foreignKey:ServiceID" json:"service,omitempty"`
	AddOns  []OrderAddOn `gorm:"foreignKey:OrderItemID" json:"addOns"`
}

func (i *OrderItem) BeforeCreate(_ *gorm.DB) error {
	if i.ID == "" {
		i.ID = uuid.NewString()
	}
	return nil
}

// OrderAddOn stores a price snapshot of an add-on used by an order item.
type OrderAddOn struct {
	ID          string    `gorm:"type:char(36);primaryKey" json:"id"`
	OrderID     string    `gorm:"type:varchar(24);not null;index" json:"orderId"`
	OrderItemID *string   `gorm:"type:char(36);index" json:"orderItemId"`
	AddOnID     string    `gorm:"type:varchar(60);not null" json:"addOnId"`
	Name        string    `gorm:"size:120;not null" json:"name"`
	PriceCents  int64     `gorm:"not null" json:"priceCents"`
	CreatedAt   time.Time `json:"createdAt"`
}

func (o *OrderAddOn) BeforeCreate(_ *gorm.DB) error {
	if o.ID == "" {
		o.ID = uuid.NewString()
	}
	return nil
}

// Review is the rating a customer leaves after a completed order.
type Review struct {
	ID         string    `gorm:"type:char(36);primaryKey" json:"id"`
	OrderID    string    `gorm:"type:varchar(24);uniqueIndex;not null" json:"orderId"`
	CustomerID string    `gorm:"type:char(36);not null;index" json:"customerId"`
	ProviderID string    `gorm:"type:char(36);not null;index" json:"providerId"`
	Rating     int       `gorm:"not null" json:"rating"`
	Tags       []string  `gorm:"serializer:json" json:"tags"`
	Comment    string    `gorm:"size:500" json:"comment"`
	CreatedAt  time.Time `json:"createdAt"`
}

func (r *Review) BeforeCreate(_ *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	return nil
}

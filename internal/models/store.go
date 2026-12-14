package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Store (marketplace) models. Every product belongs to a Seller: Wash Home
// itself (the platform seller) or a sponsor. An order is split into one
// SellerOrder per seller, so each seller only ever sees and ships its part.

type SellerKind string

const (
	SellerPlatform SellerKind = "platform"
	SellerSponsor  SellerKind = "sponsor"
)

type SellerStatus string

const (
	SellerActive    SellerStatus = "active"
	SellerSuspended SellerStatus = "suspended"
)

// PlatformSellerID is the seller of products Wash Home sells itself.
const PlatformSellerID = "seller-washhome"

type Seller struct {
	ID    string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	Kind  SellerKind `gorm:"size:20;not null;default:'sponsor';index" json:"kind"`
	Name  string     `gorm:"size:120;not null" json:"name"`
	Slug  string     `gorm:"size:140;uniqueIndex;not null" json:"slug"`
	Email string     `gorm:"size:190" json:"email"`
	Phone string     `gorm:"size:32" json:"phone"`
	// Document is the CNPJ/CPF of the business.
	Document string       `gorm:"size:20" json:"document"`
	Status   SellerStatus `gorm:"size:20;not null;default:'active';index" json:"status"`
	// CommissionPercent is kept by Wash Home on each sale of this seller.
	CommissionPercent float64 `gorm:"not null;default:0" json:"commissionPercent"`
	// Plan names the sponsor's commercial plan (not enforced yet).
	Plan      string    `gorm:"size:40" json:"plan"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (s *Seller) BeforeCreate(_ *gorm.DB) error {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	return nil
}

// SellerMember links a sponsor user to the seller it manages. A user belongs
// to at most one seller.
type SellerMember struct {
	UserID    string    `gorm:"type:char(36);primaryKey" json:"userId"`
	SellerID  string    `gorm:"type:varchar(36);not null;index" json:"sellerId"`
	CreatedAt time.Time `json:"createdAt"`
	User      *User     `gorm:"foreignKey:UserID" json:"user,omitempty"`
}

// ProductCategory is a tree: categories with ParentID nil, subcategories
// under them.
type ProductCategory struct {
	ID        string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	ParentID  *string   `gorm:"type:varchar(36);index" json:"parentId"`
	Name      string    `gorm:"size:80;not null" json:"name"`
	Slug      string    `gorm:"size:100;uniqueIndex;not null" json:"slug"`
	Position  int       `gorm:"not null;default:0" json:"position"`
	Active    bool      `gorm:"not null;default:true" json:"active"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (c *ProductCategory) BeforeCreate(_ *gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	return nil
}

type ProductStatus string

const (
	ProductDraft         ProductStatus = "draft"
	ProductPendingReview ProductStatus = "pending_review"
	ProductPublished     ProductStatus = "published"
	ProductInactive      ProductStatus = "inactive"
)

func (s ProductStatus) Valid() bool {
	switch s {
	case ProductDraft, ProductPendingReview, ProductPublished, ProductInactive:
		return true
	}
	return false
}

// ProductSpec is one line of the technical information table.
type ProductSpec struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type Product struct {
	ID         string `gorm:"type:char(36);primaryKey" json:"id"`
	SellerID   string `gorm:"type:varchar(36);not null;index;uniqueIndex:idx_product_seller_sku" json:"sellerId"`
	CategoryID string `gorm:"type:varchar(36);not null;index" json:"categoryId"`
	// SKU is the product code, unique per seller.
	SKU         string `gorm:"size:60;not null;uniqueIndex:idx_product_seller_sku" json:"sku"`
	Name        string `gorm:"size:160;not null" json:"name"`
	Slug        string `gorm:"size:200;uniqueIndex;not null" json:"slug"`
	Summary     string `gorm:"size:255" json:"summary"`
	Description string `gorm:"type:text" json:"description"`
	Brand       string `gorm:"size:80;index" json:"brand"`
	PriceCents  int64  `gorm:"not null;index" json:"priceCents"`
	// CompareAtPriceCents is the "de" price shown struck through, when higher.
	CompareAtPriceCents int64         `gorm:"not null;default:0" json:"compareAtPriceCents"`
	Stock               int           `gorm:"not null;default:0" json:"stock"`
	Status              ProductStatus `gorm:"size:20;not null;default:'draft';index" json:"status"`
	// Featured products open the store page; sponsored ones are ranked first
	// and badged in listings. Both are set by admins only.
	Featured  bool          `gorm:"not null;default:false;index" json:"featured"`
	Sponsored bool          `gorm:"not null;default:false;index" json:"sponsored"`
	Specs     []ProductSpec `gorm:"serializer:json" json:"specs"`
	// Images are file names under products/<id>/ in the store; the first one
	// is the cover.
	Images      []string       `gorm:"serializer:json" json:"images"`
	SoldCount   int            `gorm:"not null;default:0;index" json:"soldCount"`
	ApprovedAt  *time.Time     `json:"approvedAt"`
	PublishedAt *time.Time     `gorm:"index" json:"publishedAt"`
	CreatedAt   time.Time      `gorm:"index" json:"createdAt"`
	UpdatedAt   time.Time      `json:"updatedAt"`
	DeletedAt   gorm.DeletedAt `gorm:"index" json:"-"`

	Seller   *Seller          `gorm:"foreignKey:SellerID" json:"seller,omitempty"`
	Category *ProductCategory `gorm:"foreignKey:CategoryID" json:"category,omitempty"`
}

func (p *Product) BeforeCreate(_ *gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.Status == "" {
		p.Status = ProductDraft
	}
	return nil
}

// ProductChange records who changed a product and what (change history).
type ProductChange struct {
	ID        string         `gorm:"type:char(36);primaryKey" json:"id"`
	ProductID string         `gorm:"type:char(36);not null;index" json:"productId"`
	ActorID   string         `gorm:"type:char(36);not null" json:"actorId"`
	Action    string         `gorm:"size:30;not null" json:"action"`
	Changes   map[string]any `gorm:"serializer:json" json:"changes"`
	CreatedAt time.Time      `gorm:"index" json:"createdAt"`
	Actor     *User          `gorm:"foreignKey:ActorID" json:"actor,omitempty"`
}

func (c *ProductChange) BeforeCreate(_ *gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	return nil
}

type CartItem struct {
	UserID    string    `gorm:"type:char(36);primaryKey" json:"userId"`
	ProductID string    `gorm:"type:char(36);primaryKey" json:"productId"`
	Quantity  int       `gorm:"not null" json:"quantity"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Product   *Product  `gorm:"foreignKey:ProductID" json:"product,omitempty"`
}

// StoreOrderStatus follows the payment; shipping is tracked per seller.
type StoreOrderStatus string

const (
	StoreOrderPendingPayment StoreOrderStatus = "pending_payment"
	StoreOrderPaid           StoreOrderStatus = "paid"
	StoreOrderCompleted      StoreOrderStatus = "completed"
	StoreOrderCancelled      StoreOrderStatus = "cancelled"
)

// ShippingAddress is a copy of the buyer's address at checkout.
type ShippingAddress struct {
	Label      string `json:"label"`
	Street     string `json:"street"`
	Number     string `json:"number"`
	Complement string `json:"complement"`
	District   string `json:"district"`
	City       string `json:"city"`
	State      string `json:"state"`
	Zip        string `json:"zip"`
}

type StoreOrder struct {
	ID      string `gorm:"type:varchar(24);primaryKey" json:"id"`
	BuyerID string `gorm:"type:char(36);not null;index" json:"buyerId"`
	// IdempotencyKey is the client's Idempotency-Key: a retried checkout returns this order.
	IdempotencyKey *string          `gorm:"size:64;uniqueIndex" json:"-"`
	Status         StoreOrderStatus `gorm:"size:24;not null;index" json:"status"`
	SubtotalCents  int64            `gorm:"not null" json:"subtotalCents"`
	// ShippingCents is 0 until a shipping integration quotes it.
	ShippingCents         int64           `gorm:"not null;default:0" json:"shippingCents"`
	TotalCents            int64           `gorm:"not null" json:"totalCents"`
	PaymentMethod         PaymentMethod   `gorm:"size:20;not null" json:"paymentMethod"`
	PaymentStatus         PaymentState    `gorm:"size:24;not null;default:'pending';index" json:"paymentStatus"`
	StripePaymentIntentID string          `gorm:"size:64;index" json:"-"`
	StripeClientSecret    string          `gorm:"size:255" json:"-"`
	PaidAt                *time.Time      `json:"paidAt"`
	CancelledAt           *time.Time      `json:"cancelledAt"`
	ShippingAddress       ShippingAddress `gorm:"serializer:json" json:"shippingAddress"`
	CreatedAt             time.Time       `gorm:"index" json:"createdAt"`
	UpdatedAt             time.Time       `json:"updatedAt"`

	Buyer        *User         `gorm:"foreignKey:BuyerID" json:"buyer,omitempty"`
	SellerOrders []SellerOrder `gorm:"foreignKey:StoreOrderID" json:"sellerOrders,omitempty"`
}

type FulfillmentStatus string

const (
	FulfillmentPending    FulfillmentStatus = "pending"
	FulfillmentProcessing FulfillmentStatus = "processing"
	FulfillmentShipped    FulfillmentStatus = "shipped"
	FulfillmentDelivered  FulfillmentStatus = "delivered"
	FulfillmentCancelled  FulfillmentStatus = "cancelled"
)

var fulfillmentFlow = []FulfillmentStatus{FulfillmentPending, FulfillmentProcessing, FulfillmentShipped, FulfillmentDelivered}

// Next returns the following fulfillment step.
func (s FulfillmentStatus) Next() (FulfillmentStatus, bool) {
	for i, v := range fulfillmentFlow {
		if v == s && i < len(fulfillmentFlow)-1 {
			return fulfillmentFlow[i+1], true
		}
	}
	return "", false
}

// SellerOrder is the part of a store order one seller ships and gets paid for.
type SellerOrder struct {
	ID              string            `gorm:"type:char(36);primaryKey" json:"id"`
	StoreOrderID    string            `gorm:"type:varchar(24);not null;index" json:"storeOrderId"`
	SellerID        string            `gorm:"type:varchar(36);not null;index" json:"sellerId"`
	Status          FulfillmentStatus `gorm:"size:20;not null;default:'pending';index" json:"status"`
	SubtotalCents   int64             `gorm:"not null" json:"subtotalCents"`
	CommissionCents int64             `gorm:"not null;default:0" json:"commissionCents"`
	// SellerAmountCents is what the seller receives (subtotal - commission).
	SellerAmountCents int64      `gorm:"not null;default:0" json:"sellerAmountCents"`
	TrackingCode      string     `gorm:"size:60" json:"trackingCode"`
	ShippedAt         *time.Time `json:"shippedAt"`
	DeliveredAt       *time.Time `json:"deliveredAt"`
	CreatedAt         time.Time  `gorm:"index" json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`

	Seller     *Seller          `gorm:"foreignKey:SellerID" json:"seller,omitempty"`
	StoreOrder *StoreOrder      `gorm:"foreignKey:StoreOrderID" json:"storeOrder,omitempty"`
	Items      []StoreOrderItem `gorm:"foreignKey:SellerOrderID" json:"items,omitempty"`
}

func (o *SellerOrder) BeforeCreate(_ *gorm.DB) error {
	if o.ID == "" {
		o.ID = uuid.NewString()
	}
	return nil
}

// StoreOrderItem copies the product as it was sold.
type StoreOrderItem struct {
	ID             string    `gorm:"type:char(36);primaryKey" json:"id"`
	SellerOrderID  string    `gorm:"type:char(36);not null;index" json:"sellerOrderId"`
	ProductID      string    `gorm:"type:char(36);not null;index" json:"productId"`
	ProductName    string    `gorm:"size:160;not null" json:"productName"`
	SKU            string    `gorm:"size:60" json:"sku"`
	Image          string    `gorm:"size:255" json:"image"`
	UnitPriceCents int64     `gorm:"not null" json:"unitPriceCents"`
	Quantity       int       `gorm:"not null" json:"quantity"`
	TotalCents     int64     `gorm:"not null" json:"totalCents"`
	CreatedAt      time.Time `json:"createdAt"`
}

func (i *StoreOrderItem) BeforeCreate(_ *gorm.DB) error {
	if i.ID == "" {
		i.ID = uuid.NewString()
	}
	return nil
}

package dto

import (
	"time"

	"github.com/washhome/api/internal/models"
)

// Store money is always in cents.

// ProductImagePath is the public API path of a product image.
func ProductImagePath(productID, name string) string {
	return "media/products/" + productID + "/" + name
}

type SellerSummary struct {
	ID   string            `json:"id"`
	Name string            `json:"name"`
	Slug string            `json:"slug"`
	Kind models.SellerKind `json:"kind"`
}

type Seller struct {
	SellerSummary
	Email             string              `json:"email"`
	Phone             string              `json:"phone"`
	Document          string              `json:"document"`
	Status            models.SellerStatus `json:"status"`
	CommissionPercent float64             `json:"commissionPercent"`
	Plan              string              `json:"plan"`
	CreatedAt         time.Time           `json:"createdAt"`
	Members           []User              `json:"members,omitempty"`
	ProductCount      int64               `json:"productCount"`
}

func FromSellerSummary(s models.Seller) SellerSummary {
	return SellerSummary{ID: s.ID, Name: s.Name, Slug: s.Slug, Kind: s.Kind}
}

func FromSeller(s models.Seller) Seller {
	return Seller{
		SellerSummary:     FromSellerSummary(s),
		Email:             s.Email,
		Phone:             s.Phone,
		Document:          s.Document,
		Status:            s.Status,
		CommissionPercent: s.CommissionPercent,
		Plan:              s.Plan,
		CreatedAt:         s.CreatedAt,
	}
}

type Category struct {
	ID       string     `json:"id"`
	ParentID *string    `json:"parentId"`
	Name     string     `json:"name"`
	Slug     string     `json:"slug"`
	Position int        `json:"position"`
	Active   bool       `json:"active"`
	Children []Category `json:"children,omitempty"`
}

func FromCategory(c models.ProductCategory) Category {
	return Category{ID: c.ID, ParentID: c.ParentID, Name: c.Name, Slug: c.Slug, Position: c.Position, Active: c.Active}
}

type Product struct {
	ID                  string               `json:"id"`
	Slug                string               `json:"slug"`
	SKU                 string               `json:"sku"`
	Name                string               `json:"name"`
	Summary             string               `json:"summary"`
	Description         string               `json:"description"`
	Brand               string               `json:"brand"`
	PriceCents          int64                `json:"priceCents"`
	CompareAtPriceCents int64                `json:"compareAtPriceCents"`
	Stock               int                  `json:"stock"`
	Status              models.ProductStatus `json:"status"`
	Featured            bool                 `json:"featured"`
	Sponsored           bool                 `json:"sponsored"`
	Specs               []models.ProductSpec `json:"specs"`
	Images              []string             `json:"images"`
	SoldCount           int                  `json:"soldCount"`
	CategoryID          string               `json:"categoryId"`
	Category            *Category            `json:"category,omitempty"`
	Seller              *SellerSummary       `json:"seller,omitempty"`
	ApprovedAt          *time.Time           `json:"approvedAt,omitempty"`
	PublishedAt         *time.Time           `json:"publishedAt,omitempty"`
	CreatedAt           time.Time            `json:"createdAt"`
	UpdatedAt           time.Time            `json:"updatedAt"`
}

func FromProduct(p models.Product) Product {
	images := make([]string, 0, len(p.Images))
	for _, name := range p.Images {
		images = append(images, ProductImagePath(p.ID, name))
	}
	specs := p.Specs
	if specs == nil {
		specs = []models.ProductSpec{}
	}
	out := Product{
		ID: p.ID, Slug: p.Slug, SKU: p.SKU, Name: p.Name, Summary: p.Summary, Description: p.Description,
		Brand: p.Brand, PriceCents: p.PriceCents, CompareAtPriceCents: p.CompareAtPriceCents, Stock: p.Stock,
		Status: p.Status, Featured: p.Featured, Sponsored: p.Sponsored, Specs: specs, Images: images,
		SoldCount: p.SoldCount, CategoryID: p.CategoryID, ApprovedAt: p.ApprovedAt, PublishedAt: p.PublishedAt,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	if p.Category != nil {
		c := FromCategory(*p.Category)
		out.Category = &c
	}
	if p.Seller != nil {
		s := FromSellerSummary(*p.Seller)
		out.Seller = &s
	}
	return out
}

func FromProducts(list []models.Product) []Product {
	out := make([]Product, 0, len(list))
	for _, p := range list {
		out = append(out, FromProduct(p))
	}
	return out
}

// ---- Requests ----

type ProductSpecInput struct {
	Label string `json:"label" binding:"required,max=60"`
	Value string `json:"value" binding:"required,max=200"`
}

// ProductInput creates or (with pointers left nil) partially updates a
// product. Featured, Sponsored and SellerID are honoured for admins only.
type ProductInput struct {
	Name                *string             `json:"name" binding:"omitempty,min=3,max=160"`
	SKU                 *string             `json:"sku" binding:"omitempty,min=1,max=60"`
	CategoryID          *string             `json:"categoryId" binding:"omitempty,max=36"`
	Summary             *string             `json:"summary" binding:"omitempty,max=255"`
	Description         *string             `json:"description" binding:"omitempty,max=10000"`
	Brand               *string             `json:"brand" binding:"omitempty,max=80"`
	PriceCents          *int64              `json:"priceCents" binding:"omitempty,gte=1,lte=100000000"`
	CompareAtPriceCents *int64              `json:"compareAtPriceCents" binding:"omitempty,gte=0,lte=100000000"`
	Stock               *int                `json:"stock" binding:"omitempty,gte=0,lte=1000000"`
	Specs               *[]ProductSpecInput `json:"specs" binding:"omitempty,max=40,dive"`
	Featured            *bool               `json:"featured"`
	Sponsored           *bool               `json:"sponsored"`
	SellerID            *string             `json:"sellerId" binding:"omitempty,max=36"`
}

type ProductStatusRequest struct {
	Status models.ProductStatus `json:"status" binding:"required,oneof=draft pending_review published inactive"`
}

type ReorderImagesRequest struct {
	// Order lists the current image indexes (0-based) in their new order.
	Order []int `json:"order" binding:"required,max=12"`
}

type CategoryInput struct {
	Name     *string `json:"name" binding:"omitempty,min=2,max=80"`
	ParentID *string `json:"parentId" binding:"omitempty,max=36"`
	Position *int    `json:"position" binding:"omitempty,gte=0,lte=10000"`
	Active   *bool   `json:"active"`
}

type SellerInput struct {
	Name              *string              `json:"name" binding:"omitempty,min=2,max=120"`
	Email             *string              `json:"email" binding:"omitempty,email,max=190"`
	Phone             *string              `json:"phone" binding:"omitempty,max=32"`
	Document          *string              `json:"document" binding:"omitempty,max=20"`
	Status            *models.SellerStatus `json:"status" binding:"omitempty,oneof=active suspended"`
	CommissionPercent *float64             `json:"commissionPercent" binding:"omitempty,gte=0,lte=100"`
	Plan              *string              `json:"plan" binding:"omitempty,max=40"`
}

// CreateSellerRequest creates a sponsor and the account its team signs in with.
type CreateSellerRequest struct {
	SellerInput
	OwnerName     string `json:"ownerName" binding:"required,min=2,max=120"`
	OwnerEmail    string `json:"ownerEmail" binding:"required,email,max=190"`
	OwnerPassword string `json:"ownerPassword" binding:"required,min=6,max=72"`
}

type SetCartItemRequest struct {
	Quantity int `json:"quantity" binding:"gte=0,lte=999"`
}

type CheckoutRequest struct {
	AddressID     string               `json:"addressId" binding:"required"`
	PaymentMethod models.PaymentMethod `json:"paymentMethod" binding:"required,oneof=pix creditCard"`
	// From the Idempotency-Key header.
	IdempotencyKey string `json:"-"`
}

type StorePaymentRequest struct {
	PaymentMethod models.PaymentMethod `json:"paymentMethod" binding:"required,oneof=pix creditCard"`
}

type FulfillmentRequest struct {
	Status       models.FulfillmentStatus `json:"status" binding:"required,oneof=processing shipped delivered cancelled"`
	TrackingCode string                   `json:"trackingCode" binding:"omitempty,max=60"`
}

// ---- Cart and orders ----

type CartLine struct {
	Product  Product `json:"product"`
	Quantity int     `json:"quantity"`
	// Problem explains why this line can't be bought now ("sem estoque").
	Problem    string `json:"problem,omitempty"`
	TotalCents int64  `json:"totalCents"`
}

type Cart struct {
	Items         []CartLine `json:"items"`
	ItemCount     int        `json:"itemCount"`
	SubtotalCents int64      `json:"subtotalCents"`
	CanCheckout   bool       `json:"canCheckout"`
}

type StoreOrderItem struct {
	ID             string `json:"id"`
	ProductID      string `json:"productId"`
	ProductName    string `json:"productName"`
	SKU            string `json:"sku"`
	Image          string `json:"image,omitempty"`
	UnitPriceCents int64  `json:"unitPriceCents"`
	Quantity       int    `json:"quantity"`
	TotalCents     int64  `json:"totalCents"`
}

type SellerOrder struct {
	ID                string                   `json:"id"`
	StoreOrderID      string                   `json:"storeOrderId"`
	Seller            *SellerSummary           `json:"seller,omitempty"`
	Status            models.FulfillmentStatus `json:"status"`
	SubtotalCents     int64                    `json:"subtotalCents"`
	CommissionCents   int64                    `json:"commissionCents"`
	SellerAmountCents int64                    `json:"sellerAmountCents"`
	TrackingCode      string                   `json:"trackingCode"`
	ShippedAt         *time.Time               `json:"shippedAt,omitempty"`
	DeliveredAt       *time.Time               `json:"deliveredAt,omitempty"`
	CreatedAt         time.Time                `json:"createdAt"`
	Items             []StoreOrderItem         `json:"items"`
	// Order is filled for seller-side lists (buyer, address, payment).
	Order *StoreOrder `json:"order,omitempty"`
}

type StoreOrder struct {
	ID              string                  `json:"id"`
	Status          models.StoreOrderStatus `json:"status"`
	SubtotalCents   int64                   `json:"subtotalCents"`
	ShippingCents   int64                   `json:"shippingCents"`
	TotalCents      int64                   `json:"totalCents"`
	PaymentMethod   models.PaymentMethod    `json:"paymentMethod"`
	PaymentStatus   models.PaymentState     `json:"paymentStatus"`
	PaidAt          *time.Time              `json:"paidAt,omitempty"`
	CancelledAt     *time.Time              `json:"cancelledAt,omitempty"`
	ShippingAddress models.ShippingAddress  `json:"shippingAddress"`
	CreatedAt       time.Time               `json:"createdAt"`
	Buyer           *Customer               `json:"buyer,omitempty"`
	SellerOrders    []SellerOrder           `json:"sellerOrders,omitempty"`
	ItemCount       int                     `json:"itemCount"`
}

func fromStoreOrderItem(i models.StoreOrderItem) StoreOrderItem {
	out := StoreOrderItem{
		ID: i.ID, ProductID: i.ProductID, ProductName: i.ProductName, SKU: i.SKU,
		UnitPriceCents: i.UnitPriceCents, Quantity: i.Quantity, TotalCents: i.TotalCents,
	}
	// The snapshot keeps the cover's file name; it stays served while the product keeps it.
	if i.Image != "" {
		out.Image = ProductImagePath(i.ProductID, i.Image)
	}
	return out
}

func FromSellerOrder(o models.SellerOrder) SellerOrder {
	out := SellerOrder{
		ID: o.ID, StoreOrderID: o.StoreOrderID, Status: o.Status, SubtotalCents: o.SubtotalCents,
		CommissionCents: o.CommissionCents, SellerAmountCents: o.SellerAmountCents, TrackingCode: o.TrackingCode,
		ShippedAt: o.ShippedAt, DeliveredAt: o.DeliveredAt, CreatedAt: o.CreatedAt, Items: []StoreOrderItem{},
	}
	if o.Seller != nil {
		s := FromSellerSummary(*o.Seller)
		out.Seller = &s
	}
	for _, i := range o.Items {
		out.Items = append(out.Items, fromStoreOrderItem(i))
	}
	if o.StoreOrder != nil {
		so := FromStoreOrder(*o.StoreOrder)
		out.Order = &so
	}
	return out
}

func FromStoreOrder(o models.StoreOrder) StoreOrder {
	out := StoreOrder{
		ID: o.ID, Status: o.Status, SubtotalCents: o.SubtotalCents, ShippingCents: o.ShippingCents,
		TotalCents: o.TotalCents, PaymentMethod: o.PaymentMethod, PaymentStatus: o.PaymentStatus,
		PaidAt: o.PaidAt, CancelledAt: o.CancelledAt, ShippingAddress: o.ShippingAddress, CreatedAt: o.CreatedAt,
	}
	if o.Buyer != nil {
		out.Buyer = &Customer{ID: o.Buyer.ID, Name: o.Buyer.Name, Phone: o.Buyer.Phone}
	}
	for _, so := range o.SellerOrders {
		so.StoreOrder = nil
		dto := FromSellerOrder(so)
		out.SellerOrders = append(out.SellerOrders, dto)
		for _, i := range so.Items {
			out.ItemCount += i.Quantity
		}
	}
	return out
}

// StoreCheckout is the answer to checkout and to (re)starting the payment.
type StoreCheckout struct {
	Order          StoreOrder `json:"order"`
	ClientSecret   string     `json:"clientSecret,omitempty"`
	PublishableKey string     `json:"publishableKey,omitempty"`
}

// ---- Catalog search ----

type BrandFacet struct {
	Brand string `json:"brand"`
	Count int64  `json:"count"`
}

type ProductFacets struct {
	Brands        []BrandFacet `json:"brands"`
	MinPriceCents int64        `json:"minPriceCents"`
	MaxPriceCents int64        `json:"maxPriceCents"`
}

// ---- Dashboards ----

type SalesPoint struct {
	Date         string `json:"date"`
	Orders       int64  `json:"orders"`
	RevenueCents int64  `json:"revenueCents"`
}

type TopProduct struct {
	ProductID    string `json:"productId"`
	Name         string `json:"name"`
	Quantity     int64  `json:"quantity"`
	RevenueCents int64  `json:"revenueCents"`
}

type StoreStats struct {
	Orders          int64        `json:"orders"`
	RevenueCents    int64        `json:"revenueCents"`
	CommissionCents int64        `json:"commissionCents"`
	NetCents        int64        `json:"netCents"`
	ItemsSold       int64        `json:"itemsSold"`
	AverageCents    int64        `json:"averageCents"`
	PendingShipment int64        `json:"pendingShipment"`
	Products        int64        `json:"products"`
	Published       int64        `json:"published"`
	LowStock        int64        `json:"lowStock"`
	AwaitingReview  int64        `json:"awaitingReview"`
	Series          []SalesPoint `json:"series"`
	TopProducts     []TopProduct `json:"topProducts"`
}

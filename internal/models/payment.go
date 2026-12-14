package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Payment tracks the Stripe (or cash) settlement of an order.
type Payment struct {
	ID                    string        `gorm:"type:char(36);primaryKey" json:"id"`
	OrderID               string        `gorm:"type:varchar(24);uniqueIndex;not null" json:"orderId"`
	CustomerID            string        `gorm:"type:char(36);not null;index" json:"customerId"`
	ProviderID            *string       `gorm:"type:char(36);index" json:"providerId"`
	AmountCents           int64         `gorm:"not null" json:"amountCents"`
	PlatformFeeCents      int64         `gorm:"not null;default:0" json:"platformFeeCents"`
	ProviderAmountCents   int64         `gorm:"not null;default:0" json:"providerAmountCents"`
	Currency              string        `gorm:"size:3;not null;default:'brl'" json:"currency"`
	Method                PaymentMethod `gorm:"size:20;not null" json:"method"`
	Status                PaymentState  `gorm:"size:24;not null;default:'pending';index" json:"status"`
	StripePaymentIntentID string        `gorm:"size:64;index" json:"stripePaymentIntentId,omitempty"`
	StripeClientSecret    string        `gorm:"size:255" json:"stripeClientSecret,omitempty"`
	StripeChargeID        string        `gorm:"size:64" json:"stripeChargeId,omitempty"`
	StripeTransferID      string        `gorm:"size:64" json:"stripeTransferId,omitempty"`
	FailureMessage        string        `gorm:"size:255" json:"failureMessage,omitempty"`
	PaidAt                *time.Time    `json:"paidAt"`
	RefundedAt            *time.Time    `json:"refundedAt"`
	// RefundClaimedAt marks the one caller allowed to ask Stripe for the refund.
	RefundClaimedAt *time.Time `json:"-"`
	PaidOutAt       *time.Time `json:"paidOutAt"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

func (p *Payment) BeforeCreate(_ *gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.Currency == "" {
		p.Currency = "brl"
	}
	if p.Status == "" {
		p.Status = PaymentPending
	}
	return nil
}

// StripeWebhookEvent stores processed Stripe events so retries are idempotent.
type StripeWebhookEvent struct {
	ID          string    `gorm:"type:varchar(80);primaryKey" json:"id"`
	Type        string    `gorm:"size:80;not null;index" json:"type"`
	ProcessedAt time.Time `json:"processedAt"`
	CreatedAt   time.Time `json:"createdAt"`
}

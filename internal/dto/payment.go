package dto

import (
	"encoding/json"
	"time"

	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/pricing"
)

// Payment mirrors the payment state exposed to clients.
type Payment struct {
	ID             string               `json:"id"`
	OrderID        string               `json:"orderId"`
	Amount         float64              `json:"amount"`
	AmountCents    int64                `json:"amountCents"`
	PlatformFee    float64              `json:"platformFee"`
	ProviderAmount float64              `json:"providerAmount"`
	Currency       string               `json:"currency"`
	Method         models.PaymentMethod `json:"method"`
	Status         models.PaymentState  `json:"status"`
	ClientSecret   string               `json:"clientSecret,omitempty"`
	RequiresAction bool                 `json:"requiresAction"`
	NextAction     json.RawMessage      `json:"nextAction,omitempty"`
	PaidAt         *time.Time           `json:"paidAt,omitempty"`
	RefundedAt     *time.Time           `json:"refundedAt,omitempty"`
	PaidOutAt      *time.Time           `json:"paidOutAt,omitempty"`
}

type CreatePaymentIntentRequest struct {
	// Method overrides the order payment method when provided.
	Method models.PaymentMethod `json:"method" binding:"omitempty,oneof=pix creditCard"`
}

type PaymentIntentResponse struct {
	Payment         Payment `json:"payment"`
	PaymentIntentID string  `json:"paymentIntentId,omitempty"`
	ClientSecret    string  `json:"clientSecret,omitempty"`
	PublishableKey  string  `json:"publishableKey,omitempty"`
}

// EarningsSummary totals BRL only; each payment says its own currency.
type EarningsSummary struct {
	TotalEarned      float64        `json:"totalEarned"`
	TotalPending     float64        `json:"totalPending"`
	CompletedOrders  int64          `json:"completedOrders"`
	Currency         string         `json:"currency"`
	Payments         []EarningsItem `json:"payments"`
}

type EarningsItem struct {
	OrderID        string     `json:"orderId"`
	ProviderAmount float64    `json:"providerAmount"`
	Currency       string     `json:"currency"`
	Status         string     `json:"status"`
	CompletedAt    *time.Time `json:"completedAt,omitempty"`
	PaidOutAt      *time.Time `json:"paidOutAt,omitempty"`
}

type ConnectOnboardingResponse struct {
	AccountID string `json:"accountId"`
	URL       string `json:"url"`
	Onboarded bool   `json:"onboarded"`
}

func FromPayment(p models.Payment) Payment {
	return Payment{
		ID:             p.ID,
		OrderID:        p.OrderID,
		Amount:         pricing.Major(p.AmountCents, p.Currency),
		AmountCents:    p.AmountCents,
		PlatformFee:    pricing.Major(p.PlatformFeeCents, p.Currency),
		ProviderAmount: pricing.Major(p.ProviderAmountCents, p.Currency),
		Currency:       p.Currency,
		Method:         p.Method,
		Status:         p.Status,
		ClientSecret:   p.StripeClientSecret,
		RequiresAction: p.Status == models.PaymentRequiresAction || p.Status == models.PaymentProcessing,
		PaidAt:         p.PaidAt,
		RefundedAt:     p.RefundedAt,
		PaidOutAt:      p.PaidOutAt,
	}
}

func CentsToReais(cents int64) float64 {
	return float64(cents) / 100
}

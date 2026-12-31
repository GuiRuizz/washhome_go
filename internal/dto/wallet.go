package dto

import (
	"time"

	"github.com/washhome/api/internal/models"
)

// WalletSummary is the provider's wallet: balances in cents, the Pix key
// (masked) and the latest statement lines and payouts.
type WalletSummary struct {
	Currency               string                `json:"currency"`
	BalanceCents           int64                 `json:"balanceCents"`
	AvailableCents         int64                 `json:"availableCents"`
	PendingCents           int64                 `json:"pendingCents"`
	// OtherBalances are the balances outside BRL, one per currency.
	OtherBalances          []CurrencyBalance     `json:"otherBalances"`
	Country                string                `json:"country"`
	HasPixKey              bool                  `json:"hasPixKey"`
	PixKeyType             models.PixKeyType     `json:"pixKeyType"`
	PixKey                 string                `json:"pixKey"`
	FreeWithdrawalsLeft    int                   `json:"freeWithdrawalsLeft"`
	FreeWithdrawalsPerWeek int                   `json:"freeWithdrawalsPerWeek"`
	WithdrawalFeePercent   int                   `json:"withdrawalFeePercent"`
	MinWithdrawalCents     int64                 `json:"minWithdrawalCents"`
	WeekStartsAt           time.Time             `json:"weekStartsAt"`
	NextAutoPayoutAt       time.Time             `json:"nextAutoPayoutAt"`
	Entries                []models.WalletEntry  `json:"entries"`
	Payouts                []models.WalletPayout `json:"payouts"`
}

// CurrencyBalance is in the currency's minor unit.
type CurrencyBalance struct {
	Currency       string `json:"currency"`
	BalanceCents   int64  `json:"balanceCents"`
	AvailableCents int64  `json:"availableCents"`
	PendingCents   int64  `json:"pendingCents"`
}

// PayoutPreview is what a withdrawal costs before the provider confirms it.
type PayoutPreview struct {
	AmountCents         int64 `json:"amountCents"`
	FeeCents            int64 `json:"feeCents"`
	NetCents            int64 `json:"netCents"`
	FreeWithdrawalsLeft int   `json:"freeWithdrawalsLeft"`
}

type PayoutRequest struct {
	AmountCents int64 `json:"amountCents" binding:"required,min=1,max=100000000"`
}

type PixKeyRequest struct {
	KeyType  models.PixKeyType `json:"keyType" binding:"required,oneof=cpf cnpj email phone random"`
	Key      string            `json:"key" binding:"required,max=140"`
	Password string            `json:"password" binding:"required,max=128"`
}

type PayoutStatusRequest struct {
	Status models.PayoutStatus `json:"status" binding:"required,oneof=sent failed"`
	Ref    string              `json:"ref" binding:"max=120"`
	Reason string              `json:"reason" binding:"max=255"`
}

package models

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PixKeyType string

const (
	PixKeyCPF    PixKeyType = "cpf"
	PixKeyCNPJ   PixKeyType = "cnpj"
	PixKeyEmail  PixKeyType = "email"
	PixKeyPhone  PixKeyType = "phone"
	PixKeyRandom PixKeyType = "random"
)

var errWalletImmutable = errors.New("registros da carteira não podem ser alterados nem apagados")

// PixKeyChange records each time a provider sets or replaces the Pix key.
// Keys are stored masked. Write-once.
type PixKeyChange struct {
	ID         string     `gorm:"type:char(36);primaryKey" json:"id"`
	ProviderID string     `gorm:"type:char(36);not null;index" json:"providerId"`
	KeyType    PixKeyType `gorm:"size:10;not null" json:"keyType"`
	OldKey     string     `gorm:"size:160" json:"oldKey"`
	NewKey     string     `gorm:"size:160;not null" json:"newKey"`
	CreatedAt  time.Time  `json:"createdAt"`
}

func (c *PixKeyChange) BeforeCreate(*gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	return nil
}
func (c *PixKeyChange) BeforeUpdate(*gorm.DB) error { return errWalletImmutable }
func (c *PixKeyChange) BeforeDelete(*gorm.DB) error { return errWalletImmutable }

type WalletEntryKind string

const (
	EntryServiceCredit  WalletEntryKind = "service_credit"
	EntryPayout         WalletEntryKind = "payout"
	EntryPayoutFee      WalletEntryKind = "payout_fee"
	EntryPayoutReversal WalletEntryKind = "payout_reversal"
	EntryAdjustment     WalletEntryKind = "adjustment"
	EntryGoalBonus      WalletEntryKind = "goal_bonus"
)

// WalletEntry is one line of a provider's statement. The balance is the sum of
// the entries; the available balance only counts entries whose AvailableAt has
// passed. Write-once: corrections are new entries.
type WalletEntry struct {
	ID          string          `gorm:"type:char(36);primaryKey" json:"id"`
	ProviderID  string          `gorm:"type:char(36);not null;index" json:"providerId"`
	Kind        WalletEntryKind `gorm:"size:20;not null" json:"kind"`
	AmountCents int64           `gorm:"not null" json:"amountCents"`
	// Currency of AmountCents (minor units). Balances never mix currencies.
	Currency    string          `gorm:"size:3;not null;default:'BRL'" json:"currency"`
	AvailableAt time.Time       `gorm:"not null;index" json:"availableAt"`
	OrderID     *string         `gorm:"type:varchar(24)" json:"orderId"`
	PayoutID    *string         `gorm:"type:char(36);index" json:"payoutId"`
	// UniqueKey makes one-time entries idempotent ("credit:<order>", "reversal:<payout>").
	UniqueKey *string   `gorm:"size:80;uniqueIndex" json:"-"`
	Note      string    `gorm:"size:255" json:"note"`
	CreatedAt time.Time `json:"createdAt"`
}

func (e *WalletEntry) BeforeCreate(*gorm.DB) error {
	if e.ID == "" {
		e.ID = uuid.NewString()
	}
	return nil
}
func (e *WalletEntry) BeforeUpdate(*gorm.DB) error { return errWalletImmutable }
func (e *WalletEntry) BeforeDelete(*gorm.DB) error { return errWalletImmutable }

type PayoutKind string

const (
	PayoutAuto   PayoutKind = "auto"
	PayoutManual PayoutKind = "manual"
)

type PayoutStatus string

const (
	PayoutPending PayoutStatus = "pending"
	PayoutSent    PayoutStatus = "sent"
	PayoutFailed  PayoutStatus = "failed"
)

// WalletPayout is a Pix transfer of wallet money to the provider's key.
// AmountCents left the balance; FeeCents of it is the platform fee and
// NetCents is what the Pix sends.
type WalletPayout struct {
	ID          string       `gorm:"type:char(36);primaryKey" json:"id"`
	ProviderID  string       `gorm:"type:char(36);not null;index" json:"providerId"`
	Kind        PayoutKind   `gorm:"size:10;not null" json:"kind"`
	Status      PayoutStatus `gorm:"size:10;not null;default:'pending';index" json:"status"`
	AmountCents int64        `gorm:"not null" json:"amountCents"`
	FeeCents    int64        `gorm:"not null;default:0" json:"feeCents"`
	NetCents    int64        `gorm:"not null" json:"netCents"`
	// Outside BRL there is no Pix: the admin pays by another means.
	Currency    string       `gorm:"size:3;not null;default:'BRL'" json:"currency"`
	PixKeyType  PixKeyType   `gorm:"size:10;not null" json:"pixKeyType"`
	PixKey      string       `gorm:"size:140;not null" json:"pixKey"`
	// UniqueKey: "auto:<provider>:<date>", "retry:<payout>" or "manual:<provider>:<Idempotency-Key>".
	UniqueKey     *string    `gorm:"size:120;uniqueIndex" json:"-"`
	RetryOf       *string    `gorm:"type:char(36)" json:"retryOf"`
	ProviderRef   string     `gorm:"size:120" json:"providerRef"`
	FailureReason string     `gorm:"size:255" json:"failureReason"`
	SubmittedAt   *time.Time `json:"submittedAt"`
	SentAt        *time.Time `json:"sentAt"`
	FailedAt      *time.Time `json:"failedAt"`
	CreatedAt     time.Time  `gorm:"index" json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`

	Provider *User `gorm:"foreignKey:ProviderID" json:"provider,omitempty"`
}

func (p *WalletPayout) BeforeCreate(*gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	return nil
}

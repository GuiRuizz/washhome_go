package models

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// MaxCompletionAttempts is how many wrong completion codes a Washer may enter
// before the code locks and the order can only be closed by support.
const MaxCompletionAttempts = 5

type DisputeStatus string

const (
	DisputePending  DisputeStatus = "pending"
	DisputeApproved DisputeStatus = "approved"
	DisputeRejected DisputeStatus = "rejected"
	// DisputeClosed: the customer shared the code before support reviewed it.
	DisputeClosed DisputeStatus = "closed"
)

// CompletionDispute is a Washer's request to close an order without the
// customer's completion code, backed by photos and reviewed by support.
type CompletionDispute struct {
	ID         string        `gorm:"type:char(36);primaryKey" json:"id"`
	OrderID    string        `gorm:"type:varchar(24);not null;index" json:"orderId"`
	ProviderID string        `gorm:"type:char(36);not null;index" json:"providerId"`
	Reason     string        `gorm:"size:1000;not null" json:"reason"`
	Photos     []string      `gorm:"serializer:json;type:text;not null" json:"photos"`
	Status     DisputeStatus `gorm:"size:20;not null;default:'pending';index" json:"status"`
	ReviewerID *string       `gorm:"type:char(36)" json:"reviewerId"`
	ReviewNote string        `gorm:"size:1000" json:"reviewNote"`
	ReviewedAt *time.Time    `json:"reviewedAt"`
	CreatedAt  time.Time     `json:"createdAt"`
	UpdatedAt  time.Time     `json:"updatedAt"`

	Order    *Order `gorm:"foreignKey:OrderID" json:"order,omitempty"`
	Provider *User  `gorm:"foreignKey:ProviderID" json:"provider,omitempty"`
}

func (d *CompletionDispute) BeforeCreate(*gorm.DB) error {
	if d.ID == "" {
		d.ID = uuid.NewString()
	}
	return nil
}

type PhotoStage string

const (
	// PhotoBefore is sent by the customer before the wash starts.
	PhotoBefore PhotoStage = "before"
	// PhotoAfter is sent by the Washer when finishing the wash.
	PhotoAfter PhotoStage = "after"
)

// MaxPhotosPerStage limits the before/after photos of each car of an order.
const MaxPhotosPerStage = 5

var errPhotoImmutable = errors.New("fotos do serviço não podem ser alteradas nem apagadas")

// ServicePhoto is evidence of an order's state before or after the wash. It is
// write-once: the hooks refuse updates and deletes made through GORM.
type ServicePhoto struct {
	ID         string `gorm:"type:char(36);primaryKey" json:"id"`
	OrderID    string `gorm:"type:varchar(24);not null;index" json:"orderId"`
	UploaderID string `gorm:"type:char(36);not null" json:"uploaderId"`
	// OrderItemID is the car in the photo (empty on photos from before items).
	OrderItemID *string    `gorm:"type:char(36);index" json:"orderItemId"`
	Stage       PhotoStage `gorm:"size:10;not null" json:"stage"`
	// File is the name under orders/<order>/ in the store ("<id>.jpg").
	File      string    `gorm:"size:60;not null" json:"-"`
	CreatedAt time.Time `json:"createdAt"`
}

func (p *ServicePhoto) BeforeCreate(*gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	return nil
}

func (p *ServicePhoto) BeforeUpdate(*gorm.DB) error { return errPhotoImmutable }
func (p *ServicePhoto) BeforeDelete(*gorm.DB) error { return errPhotoImmutable }

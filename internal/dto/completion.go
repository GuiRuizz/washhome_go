package dto

import (
	"fmt"
	"time"

	"github.com/washhome/api/internal/models"
)

// Customer is the contact shown to support when reviewing a dispute.
type Customer struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

type CompleteOrderRequest struct {
	Code string `json:"code" binding:"required,min=6,max=6"`
}

type ReviewDisputeRequest struct {
	Note string `json:"note" binding:"omitempty,max=1000"`
}

// CompletionDispute is a Washer's request to close an order without the code.
// Photos are API paths (relative to /api/v1) that require the session.
type CompletionDispute struct {
	ID         string               `json:"id"`
	OrderID    string               `json:"orderId"`
	Reason     string               `json:"reason"`
	Photos     []string             `json:"photos"`
	Status     models.DisputeStatus `json:"status"`
	ReviewNote string               `json:"reviewNote,omitempty"`
	ReviewedAt *time.Time           `json:"reviewedAt,omitempty"`
	CreatedAt  time.Time            `json:"createdAt"`
	Order      *Order               `json:"order,omitempty"`
	Washer     *Provider            `json:"washer,omitempty"`
}

func FromCompletionDispute(d models.CompletionDispute) CompletionDispute {
	out := CompletionDispute{
		ID:         d.ID,
		OrderID:    d.OrderID,
		Reason:     d.Reason,
		Photos:     make([]string, len(d.Photos)),
		Status:     d.Status,
		ReviewNote: d.ReviewNote,
		ReviewedAt: d.ReviewedAt,
		CreatedAt:  d.CreatedAt,
	}
	for i := range d.Photos {
		out.Photos[i] = fmt.Sprintf("disputes/%s/photos/%d", d.ID, i+1)
	}
	if d.Order != nil {
		o := FromOrder(*d.Order)
		if d.Order.Customer != nil {
			o.Customer = &Customer{ID: d.Order.Customer.ID, Name: d.Order.Customer.Name, Phone: d.Order.Customer.Phone}
		}
		out.Order = &o
	}
	if d.Provider != nil {
		out.Washer = &Provider{ID: d.Provider.ID, Name: d.Provider.Name, Phone: d.Provider.Phone, PhotoURL: d.Provider.PhotoURL}
	}
	return out
}

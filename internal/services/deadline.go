package services

import (
	"context"
	"log/slog"
	"time"
	_ "time/tzdata" // customers' time zones must load on hosts without zoneinfo

	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
)

// Response deadlines: an on-demand request expires if no Washer accepts it
// within OnDemandWindow (counted from payment; an unpaid one also expires after
// that long). A scheduled order is cancelled if no Washer accepts it within an
// hour, or 24 hours when it is booked more than two calendar days ahead.
const (
	OnDemandWindow    = 5 * time.Minute
	shortReplyWindow  = time.Hour
	longReplyWindow   = 24 * time.Hour
	DefaultTimeZone   = "America/Sao_Paulo"
	refundClaimTTL    = 10 * time.Minute
	reasonNoReply     = "O Washer não respondeu no prazo."
	reasonNoneOnTime  = "Nenhum Washer aceitou a tempo."
	reasonNotPaidTime = "O pagamento não foi concluído a tempo."
	reasonShopNoReply = "A loja não enviou o orçamento a tempo."
	reasonQuoteLapsed = "O orçamento venceu sem ser aprovado."
)

// ScheduledRespondBy is the reply deadline of a scheduled order requested at
// now. "Days ahead" are calendar days in the customer's time zone, so a booking
// for the day after tomorrow (2 days) gets 1h and one for 3+ days gets 24h. The
// deadline never passes the booked time.
func ScheduledRespondBy(now, scheduledAt time.Time, loc *time.Location) time.Time {
	day := func(t time.Time) time.Time {
		y, m, d := t.In(loc).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) // UTC: no DST gaps between dates
	}
	window := shortReplyWindow
	if day(scheduledAt).Sub(day(now)) > 48*time.Hour {
		window = longReplyWindow
	}
	deadline := now.Add(window)
	if deadline.After(scheduledAt) {
		deadline = scheduledAt
	}
	return deadline.UTC()
}

// customerLocation loads the IANA zone the client sent, or the default.
func customerLocation(name string) (*time.Location, error) {
	if name == "" {
		name = DefaultTimeZone
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, httpx.ValidationError("fuso horário inválido")
	}
	return loc, nil
}

// startOnDemandClock gives a just-paid on-demand order its 5 minutes for a
// Washer to accept.
func startOnDemandClock(tx *gorm.DB, orderID string, paidAt time.Time) error {
	return tx.Model(&models.Order{}).
		Where("id = ? AND kind = ? AND status = ?", orderID, models.OrderOnDemand, models.OrderRequested).
		Update("respond_by", paidAt.Add(OnDemandWindow).UTC()).Error
}

// RunDeadlines calls ExpireOverdue every interval until ctx ends.
func (s *OrderService) RunDeadlines(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ExpireOverdue(ctx, time.Now())
		}
	}
}

// ExpireOverdue closes unaccepted orders past their deadline and refunds them.
// Safe to run again or on several instances at once: each order is closed by
// one compare-and-set, and RefundOrder claims each payment before refunding.
// It also retries refunds of closed orders that are still paid (a crash or a
// Stripe error after closing, or a payment that arrived after expiry).
func (s *OrderService) ExpireOverdue(ctx context.Context, now time.Time) {
	now = now.UTC()
	var overdue []models.Order
	if err := s.db.WithContext(ctx).Select("id", "kind", "payment_status").
		Where("status = ? AND provider_id IS NULL AND respond_by < ?", models.OrderRequested, now).
		Find(&overdue).Error; err != nil {
		slog.Error("deadline job: list overdue orders", "error", err)
		return
	}
	for _, o := range overdue {
		status, reason := models.OrderCancelled, reasonNoReply
		if o.Kind == models.OrderOnDemand {
			status, reason = models.OrderExpired, reasonNoneOnTime
			if o.PaymentStatus != models.PaymentPaid {
				reason = reasonNotPaidTime
			}
		}
		res := s.db.WithContext(ctx).Model(&models.Order{}).
			Where("id = ? AND status = ? AND provider_id IS NULL AND respond_by < ?", o.ID, models.OrderRequested, now).
			Updates(map[string]interface{}{"status": status, "cancelled_at": now, "cancellation_reason": reason})
		if res.Error != nil {
			slog.Error("deadline job: close order", "order_id", o.ID, "error", res.Error)
			continue
		}
		if res.RowsAffected == 0 {
			continue // accepted or closed by someone else meanwhile
		}
		if err := s.payment.RefundOrder(ctx, o.ID); err != nil {
			slog.Error("deadline job: refund", "order_id", o.ID, "error", err)
		}
	}

	// Detail orders: the shop did not quote in time, or the quote lapsed unpaid.
	var quotes []models.Order
	if err := s.db.WithContext(ctx).Select("id", "status").
		Where("kind = ? AND status IN ? AND respond_by < ?", models.OrderDetail,
			[]models.OrderStatus{models.OrderQuoteRequested, models.OrderQuoted}, now).
		Find(&quotes).Error; err != nil {
		slog.Error("deadline job: list overdue quotes", "error", err)
	}
	for _, o := range quotes {
		reason := reasonQuoteLapsed
		if o.Status == models.OrderQuoteRequested {
			reason = reasonShopNoReply
		}
		res := s.db.WithContext(ctx).Model(&models.Order{}).
			Where("id = ? AND status = ? AND respond_by < ?", o.ID, o.Status, now).
			Updates(map[string]interface{}{"status": models.OrderExpired, "cancelled_at": now, "cancellation_reason": reason})
		if res.Error != nil {
			slog.Error("deadline job: close quote", "order_id", o.ID, "error", res.Error)
			continue
		}
		if res.RowsAffected == 0 {
			continue // paid or closed meanwhile
		}
		// An open payment of a lapsed quote must not be paid later.
		if err := s.payment.RefundOrder(ctx, o.ID); err != nil {
			slog.Error("deadline job: refund quote", "order_id", o.ID, "error", err)
		}
	}

	var stuck []string
	if err := s.db.WithContext(ctx).Model(&models.Payment{}).
		Joins("JOIN orders ON orders.id = payments.order_id").
		Where("orders.status IN ? AND payments.status = ?", []models.OrderStatus{models.OrderCancelled, models.OrderExpired}, models.PaymentPaid).
		Where("payments.refund_claimed_at IS NULL OR payments.refund_claimed_at < ?", now.Add(-refundClaimTTL)).
		Pluck("payments.order_id", &stuck).Error; err != nil {
		slog.Error("deadline job: list unrefunded orders", "error", err)
		return
	}
	for _, id := range stuck {
		if err := s.payment.RefundOrder(ctx, id); err != nil {
			slog.Error("deadline job: retry refund", "order_id", id, "error", err)
		}
	}
}

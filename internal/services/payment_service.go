package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/stripe/stripe-go/v82"
	"github.com/stripe/stripe-go/v82/account"
	"github.com/stripe/stripe-go/v82/accountlink"
	"github.com/stripe/stripe-go/v82/countryspec"
	"github.com/stripe/stripe-go/v82/paymentintent"
	"github.com/stripe/stripe-go/v82/refund"
	"github.com/stripe/stripe-go/v82/webhook"
	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/pricing"
	"gorm.io/gorm"
)

// PaymentService wraps all Stripe interactions: payment intents, webhook
// reconciliation, Connect onboarding and provider transfers.
type PaymentService struct {
	// currencies this Stripe account can charge in, read once.
	currenciesMu sync.Mutex
	currencies   map[string]bool

	db      *gorm.DB
	cfg     *config.Config
	catalog *CatalogService
	// storeIntent handles PaymentIntents of store orders (StoreService).
	storeIntent func(tx *gorm.DB, pi *stripe.PaymentIntent) error
}

// OnStoreIntent routes webhook events of store orders to the store.
func (s *PaymentService) OnStoreIntent(fn func(tx *gorm.DB, pi *stripe.PaymentIntent) error) {
	s.storeIntent = fn
}

type IntentResult struct {
	Payment    models.Payment
	Intent     *stripe.PaymentIntent
	NextAction json.RawMessage
}

func NewPaymentService(db *gorm.DB, cfg *config.Config, catalog *CatalogService) *PaymentService {
	if cfg.StripeEnabled() {
		stripe.Key = cfg.StripeSecretKey
	}
	return &PaymentService{db: db, cfg: cfg, catalog: catalog}
}

// AcceptsCurrency reports whether this Stripe account can charge in a currency.
// It is nil when that is not known: Stripe is not configured or did not answer.
func (s *PaymentService) AcceptsCurrency(currency string) *bool {
	if !s.cfg.StripeEnabled() {
		return nil
	}
	s.currenciesMu.Lock()
	defer s.currenciesMu.Unlock()
	if s.currencies == nil {
		acct, err := account.Get()
		if err != nil {
			slog.Warn("failed to read the stripe account", "error", err)
			return nil
		}
		spec, err := countryspec.Get(acct.Country, nil)
		if err != nil {
			slog.Warn("failed to read the stripe currencies", "country", acct.Country, "error", err)
			return nil
		}
		s.currencies = map[string]bool{}
		for _, code := range spec.SupportedPaymentCurrencies {
			s.currencies[strings.ToUpper(string(code))] = true
		}
	}
	accepted := s.currencies[currency]
	return &accepted
}

func (s *PaymentService) PlatformFee(totalCents int64) int64 {
	if totalCents <= 0 {
		return 0
	}
	fee := int64(math.Round(float64(totalCents) * s.cfg.PlatformFeePercent / 100))
	if fee > totalCents {
		fee = totalCents
	}
	return fee
}

// PriceFor is what the customer pays for the Washer to receive net: the fee
// goes on top, so PlatformFee of it leaves the Washer net (give or take a cent).
func (s *PaymentService) PriceFor(net int64) int64 {
	pct := s.cfg.PlatformFeePercent
	if pct <= 0 || pct >= 100 {
		return net
	}
	return int64(math.Round(float64(net) * 100 / (100 - pct)))
}

// CreateIntent creates (or reuses) the payment for an order.
func (s *PaymentService) CreateIntent(ctx context.Context, order *models.Order, method models.PaymentMethod) (*IntentResult, error) {
	if method == "" {
		method = order.PaymentMethod
	}
	if !method.Valid() {
		return nil, httpx.BadRequest("forma de pagamento inválida")
	}
	if order.Status == models.OrderCompleted || order.Status == models.OrderCancelled {
		return nil, httpx.Conflict("não é possível pagar um pedido finalizado")
	}
	// A detail order is paid to approve its quote, while the quote is valid.
	if order.Kind == models.OrderDetail {
		switch {
		case order.Status == models.OrderQuoteRequested:
			return nil, httpx.Conflict("aguarde o orçamento da loja")
		case order.Status == models.OrderExpired:
			return nil, httpx.Conflict("o orçamento venceu; peça um novo")
		case order.Status == models.OrderQuoted && order.RespondBy != nil && !order.RespondBy.After(time.Now()):
			return nil, httpx.Conflict("o orçamento venceu; peça um novo")
		}
	}

	currency := strings.ToLower(order.Currency)
	if method == models.PaymentMethodPix && order.Currency != models.BaseCurrency {
		return nil, errPixOnlyBRL
	}

	fee := s.PlatformFee(order.TotalCents)
	providerAmount := order.TotalCents - fee

	if method == models.PaymentMethodCash {
		payment, err := s.upsertPayment(ctx, order, method, fee, providerAmount, models.PaymentPending, "", "", "")
		if err != nil {
			return nil, err
		}
		return &IntentResult{Payment: *payment}, nil
	}

	if !s.cfg.StripeEnabled() {
		return nil, httpx.ServiceUnavailable("pagamentos com cartão/Pix não configurados")
	}

	var existing models.Payment
	err := s.db.WithContext(ctx).Where("order_id = ?", order.ID).First(&existing).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, httpx.Internal(err)
	}
	if err == nil {
		switch existing.Status {
		case models.PaymentPaid, models.PaymentRefunded:
			return nil, httpx.Conflict("pedido já pago")
		case models.PaymentPending, models.PaymentRequiresAction, models.PaymentProcessing:
			// Reuse the open intent (e.g. the customer reopened the payment screen)
			// instead of cancelling it and creating a new one on every visit.
			if existing.StripePaymentIntentID != "" && existing.Method == method {
				return &IntentResult{Payment: existing}, nil
			}
		}
		if existing.StripePaymentIntentID != "" {
			if _, cancelErr := paymentintent.Cancel(existing.StripePaymentIntentID, &stripe.PaymentIntentCancelParams{}); cancelErr != nil {
				slog.Warn("failed to cancel previous payment intent", "payment_intent", existing.StripePaymentIntentID, "error", cancelErr)
			}
		}
	}

	params := &stripe.PaymentIntentParams{
		Amount:   stripe.Int64(pricing.StripeAmount(order.TotalCents, currency)),
		Currency: stripe.String(currency),
		Metadata: map[string]string{
			"order_id":    order.ID,
			"customer_id": order.CustomerID,
			"method":      string(method),
		},
		Description:   stripe.String("Wash Home - pedido " + order.ID),
		TransferGroup: stripe.String(order.ID),
	}
	switch method {
	case models.PaymentMethodCreditCard:
		params.PaymentMethodTypes = []*string{stripe.String("card")}
	case models.PaymentMethodPix:
		params.PaymentMethodTypes = []*string{stripe.String("pix")}
	}
	// Two payment screens opened at once get the same intent from Stripe
	// instead of two chargeable ones. The replaced intent is part of the key,
	// so switching method later still creates a new one.
	params.SetIdempotencyKey(fmt.Sprintf("order-intent-%s-%s-%s", order.ID, method, existing.StripePaymentIntentID))

	pi, err := paymentintent.New(params)
	if err != nil {
		return nil, stripeError(err, "não foi possível criar o pagamento")
	}

	status := mapIntentStatus(string(pi.Status))
	chargeID := ""
	if pi.LatestCharge != nil {
		chargeID = pi.LatestCharge.ID
	}
	failure := ""
	if pi.LastPaymentError != nil {
		failure = pi.LastPaymentError.Msg
	}

	payment, err := s.upsertPayment(ctx, order, method, fee, providerAmount, status, pi.ID, pi.ClientSecret, chargeID)
	if err != nil {
		return nil, err
	}
	if failure != "" {
		s.db.WithContext(ctx).Model(payment).Update("failure_message", failure)
		payment.FailureMessage = failure
	}
	// Keep the order payment method in sync when the client overrides it.
	if order.PaymentMethod != method {
		if err := s.db.WithContext(ctx).Model(order).Update("payment_method", method).Error; err != nil {
			return nil, httpx.Internal(err)
		}
		order.PaymentMethod = method
	}

	return &IntentResult{Payment: *payment, Intent: pi, NextAction: marshalNextAction(pi.NextAction)}, nil
}

// ConfirmIntent confirms a PaymentIntent server-side. This is primarily used
// for Pix, where confirmation generates the QR code returned in next_action.
func (s *PaymentService) ConfirmIntent(ctx context.Context, orderID string) (*IntentResult, error) {
	if !s.cfg.StripeEnabled() {
		return nil, httpx.ServiceUnavailable("Stripe não configurado")
	}
	var payment models.Payment
	if err := s.db.WithContext(ctx).Where("order_id = ?", orderID).First(&payment).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pagamento não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if payment.StripePaymentIntentID == "" {
		return nil, httpx.BadRequest("pedido não possui pagamento no Stripe")
	}
	if payment.Status == models.PaymentPaid {
		return &IntentResult{Payment: payment}, nil
	}
	pi, err := paymentintent.Confirm(payment.StripePaymentIntentID, &stripe.PaymentIntentConfirmParams{})
	if err != nil {
		return nil, stripeError(err, "não foi possível confirmar o pagamento")
	}
	status := mapIntentStatus(string(pi.Status))
	updates := map[string]interface{}{"status": status}
	if pi.LatestCharge != nil {
		updates["stripe_charge_id"] = pi.LatestCharge.ID
	}
	if status == models.PaymentPaid {
		updates["paid_at"] = time.Now()
	}
	if pi.LastPaymentError != nil {
		updates["failure_message"] = pi.LastPaymentError.Msg
	}
	if err := s.db.WithContext(ctx).Model(&payment).Updates(updates).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	if err := s.db.WithContext(ctx).Model(&models.Order{}).Where("id = ?", orderID).
		Update("payment_status", status).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	if status == models.PaymentPaid {
		if err := startPaidOrder(s.db.WithContext(ctx), orderID, time.Now()); err != nil {
			return nil, httpx.Internal(err)
		}
	}
	var updated models.Payment
	if err := s.db.WithContext(ctx).First(&updated, "id = ?", payment.ID).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return &IntentResult{Payment: updated, Intent: pi, NextAction: marshalNextAction(pi.NextAction)}, nil
}

// SyncPayment returns the order payment, first refreshing an open Stripe intent
// from the API. Webhooks remain the main source of truth; this keeps the status
// right when they are delayed or not running (local sandbox without stripe listen).
func (s *PaymentService) SyncPayment(ctx context.Context, orderID string) (*models.Payment, error) {
	payment, err := s.GetPayment(ctx, orderID)
	if err != nil {
		return nil, err
	}
	open := payment.Status == models.PaymentPending || payment.Status == models.PaymentRequiresAction || payment.Status == models.PaymentProcessing
	if !s.cfg.StripeEnabled() || payment.StripePaymentIntentID == "" || !open {
		return payment, nil
	}
	pi, err := paymentintent.Get(payment.StripePaymentIntentID, nil)
	if err != nil {
		slog.Warn("failed to refresh payment intent", "payment_intent", payment.StripePaymentIntentID, "error", err)
		return payment, nil
	}
	var paidOrderID string
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var applyErr error
		paidOrderID, applyErr = applyIntent(tx, pi)
		return applyErr
	}); err != nil {
		return nil, httpx.Internal(err)
	}
	s.settleIfCompleted(ctx, paidOrderID)
	return s.GetPayment(ctx, orderID)
}

func (s *PaymentService) GetPayment(ctx context.Context, orderID string) (*models.Payment, error) {
	var payment models.Payment
	if err := s.db.WithContext(ctx).Where("order_id = ?", orderID).First(&payment).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pagamento não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	return &payment, nil
}

func (s *PaymentService) upsertPayment(ctx context.Context, order *models.Order, method models.PaymentMethod, fee, providerAmount int64, status models.PaymentState, intentID, clientSecret, chargeID string) (*models.Payment, error) {
	var payment models.Payment
	err := s.db.WithContext(ctx).Where("order_id = ?", order.ID).First(&payment).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, httpx.Internal(err)
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		payment = models.Payment{
			OrderID:             order.ID,
			CustomerID:          order.CustomerID,
			ProviderID:          order.ProviderID,
			AmountCents:         order.TotalCents,
			PlatformFeeCents:    fee,
			ProviderAmountCents: providerAmount,
			Currency:            strings.ToLower(order.Currency),
			Method:              method,
			Status:              status,
		}
	} else {
		payment.AmountCents = order.TotalCents
		payment.PlatformFeeCents = fee
		payment.ProviderAmountCents = providerAmount
		payment.Method = method
		payment.Status = status
		if order.ProviderID != nil {
			payment.ProviderID = order.ProviderID
		}
	}
	if intentID != "" {
		payment.StripePaymentIntentID = intentID
	}
	if clientSecret != "" {
		payment.StripeClientSecret = clientSecret
	}
	if chargeID != "" {
		payment.StripeChargeID = chargeID
	}
	if status == models.PaymentPaid && payment.PaidAt == nil {
		now := time.Now()
		payment.PaidAt = &now
	}
	if err := s.db.WithContext(ctx).Save(&payment).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	if err := s.db.WithContext(ctx).Model(&models.Order{}).Where("id = ?", order.ID).
		Update("payment_status", payment.Status).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return &payment, nil
}

// RefundOrder refunds a paid order, or cancels the PaymentIntent of one not
// paid yet. Cash payments are marked as refunded for manual reconciliation.
// Safe to call again or concurrently: a paid payment is claimed in the database
// first, so only one caller asks Stripe for the refund (and that request also
// carries an idempotency key).
func (s *PaymentService) RefundOrder(ctx context.Context, orderID string) error {
	var payment models.Payment
	err := s.db.WithContext(ctx).Where("order_id = ?", orderID).First(&payment).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return httpx.Internal(err)
	}
	if payment.Status == models.PaymentRefunded || payment.Status == models.PaymentCancelled {
		return nil
	}
	if payment.Method != models.PaymentMethodCash && payment.StripePaymentIntentID != "" {
		if !s.cfg.StripeEnabled() {
			return httpx.ServiceUnavailable("Stripe não configurado")
		}
		if payment.Status != models.PaymentPaid {
			// Nothing was charged: cancel the intent so it can't be paid later.
			if _, err := paymentintent.Cancel(payment.StripePaymentIntentID, &stripe.PaymentIntentCancelParams{}); err != nil {
				return stripeError(err, "não foi possível cancelar o pagamento")
			}
			return s.setPaymentStatus(ctx, payment.ID, orderID, models.PaymentCancelled, nil)
		}
		now := time.Now().UTC()
		claim := s.db.WithContext(ctx).Model(&models.Payment{}).
			Where("id = ? AND status = ? AND (refund_claimed_at IS NULL OR refund_claimed_at < ?)",
				payment.ID, models.PaymentPaid, now.Add(-refundClaimTTL)).
			Update("refund_claimed_at", now)
		if claim.Error != nil {
			return httpx.Internal(claim.Error)
		}
		if claim.RowsAffected == 0 {
			return nil // another caller is refunding it, or already did
		}
		params := &stripe.RefundParams{
			PaymentIntent: stripe.String(payment.StripePaymentIntentID),
			Reason:        stripe.String("requested_by_customer"),
		}
		params.SetIdempotencyKey("order-refund-" + payment.StripePaymentIntentID)
		if _, err := refund.New(params); err != nil {
			var stripeErr *stripe.Error
			if !errors.As(err, &stripeErr) || stripeErr.Code != stripe.ErrorCodeChargeAlreadyRefunded {
				// Release the claim so a later run retries.
				s.db.WithContext(ctx).Model(&models.Payment{}).Where("id = ?", payment.ID).Update("refund_claimed_at", nil)
				return stripeError(err, "não foi possível reembolsar o pagamento")
			}
		}
	}
	now := time.Now()
	return s.setPaymentStatus(ctx, payment.ID, orderID, models.PaymentRefunded, &now)
}

func (s *PaymentService) setPaymentStatus(ctx context.Context, paymentID, orderID string, status models.PaymentState, refundedAt *time.Time) error {
	updates := map[string]interface{}{"status": status}
	if refundedAt != nil {
		updates["refunded_at"] = *refundedAt
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Payment{}).Where("id = ? AND status <> ?", paymentID, models.PaymentRefunded).
			Updates(updates).Error; err != nil {
			return err
		}
		return tx.Model(&models.Order{}).Where("id = ?", orderID).Update("payment_status", status).Error
	})
}

// SettleOrder releases the provider share after a completed order. For (old)
// cash orders the payment is just marked as paid; a paid card/Pix order
// credits the provider's wallet.
func (s *PaymentService) SettleOrder(ctx context.Context, order *models.Order) error {
	var payment models.Payment
	err := s.db.WithContext(ctx).Where("order_id = ?", order.ID).First(&payment).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return httpx.Internal(err)
	}
	if payment.PaidOutAt != nil || payment.StripeTransferID != "" {
		return nil
	}

	if payment.Method == models.PaymentMethodCash {
		if payment.Status == models.PaymentPaid {
			return nil
		}
		now := time.Now()
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&models.Payment{}).Where("id = ? AND status <> ?", payment.ID, models.PaymentPaid).
				Updates(map[string]interface{}{
					"status":  models.PaymentPaid,
					"paid_at": now,
				}).Error; err != nil {
				return err
			}
			return tx.Model(&models.Order{}).Where("id = ?", order.ID).
				Update("payment_status", models.PaymentPaid).Error
		})
	}

	if payment.Status != models.PaymentPaid || order.ProviderID == nil {
		return nil
	}

	// The provider's share goes to the wallet (paid out by Pix on Wednesdays or
	// on request), not to a Stripe Connect account. Once per order: the
	// completion and the payment webhook may both get here.
	amount := payment.ProviderAmountCents
	if amount <= 0 {
		amount = payment.AmountCents - payment.PlatformFeeCents
	}
	completedAt := time.Now()
	if order.CompletedAt != nil {
		completedAt = *order.CompletedAt
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		credited, err := creditOrder(tx, *order.ProviderID, order.ID, amount, order.Currency, completedAt)
		if err != nil || !credited {
			return err
		}
		if err := tx.Model(&models.Payment{}).Where("id = ?", payment.ID).Update("provider_id", *order.ProviderID).Error; err != nil {
			return err
		}
		if order.Currency != models.BaseCurrency {
			return nil // the total is in BRL; the wallet keeps each currency
		}
		return tx.Model(&models.ProviderProfile{}).Where("user_id = ?", *order.ProviderID).
			Update("total_earnings_cents", gorm.Expr("total_earnings_cents + ?", amount)).Error
	})
	if err != nil {
		return err
	}
	// A payment that arrives after completion may complete an earnings goal.
	if err := CheckGoals(ctx, s.db, *order.ProviderID, time.Now()); err != nil {
		slog.Error("failed to check goals", "order_id", order.ID, "error", err)
	}
	return nil
}

// ---- Stripe Connect for providers ----

func (s *PaymentService) CreateConnectOnboarding(ctx context.Context, user models.User, profile *models.ProviderProfile) (*dto.ConnectOnboardingResponse, error) {
	if !s.cfg.StripeEnabled() {
		return nil, httpx.ServiceUnavailable("Stripe não configurado")
	}
	accountID := profile.StripeAccountID
	if accountID == "" {
		acct, err := account.New(&stripe.AccountParams{
			Type:            stripe.String("express"),
			Country:         stripe.String("BR"),
			Email:           stripe.String(user.Email),
			BusinessType:    stripe.String("individual"),
			DefaultCurrency: stripe.String(s.cfg.StripeCurrency),
			Capabilities: &stripe.AccountCapabilitiesParams{
				Transfers: &stripe.AccountCapabilitiesTransfersParams{Requested: stripe.Bool(true)},
			},
			Metadata: map[string]string{"user_id": user.ID},
		})
		if err != nil {
			return nil, stripeError(err, "não foi possível criar a conta Stripe")
		}
		accountID = acct.ID
		if err := s.db.WithContext(ctx).Model(profile).Update("stripe_account_id", accountID).Error; err != nil {
			return nil, httpx.Internal(err)
		}
		profile.StripeAccountID = accountID
	}

	link, err := accountlink.New(&stripe.AccountLinkParams{
		Account:    stripe.String(accountID),
		Type:       stripe.String("account_onboarding"),
		RefreshURL: stripe.String(s.cfg.StripeConnectRefreshURL),
		ReturnURL:  stripe.String(s.cfg.StripeConnectReturnURL),
	})
	if err != nil {
		return nil, stripeError(err, "não foi possível gerar o link de onboarding")
	}
	return &dto.ConnectOnboardingResponse{
		AccountID: accountID,
		URL:       link.URL,
		Onboarded: profile.StripeOnboarded,
	}, nil
}

// ---- Webhooks ----

func (s *PaymentService) HandleWebhook(ctx context.Context, payload []byte, signature string) error {
	if s.cfg.StripeWebhookSecret == "" {
		return httpx.ServiceUnavailable("webhook do Stripe não configurado")
	}
	event, err := webhook.ConstructEvent(payload, signature, s.cfg.StripeWebhookSecret)
	if err != nil {
		return httpx.BadRequest("assinatura de webhook inválida")
	}

	var count int64
	if err := s.db.WithContext(ctx).Model(&models.StripeWebhookEvent{}).
		Where("id = ?", event.ID).Count(&count).Error; err != nil {
		return httpx.Internal(err)
	}
	if count > 0 {
		return nil
	}

	var settledOrderID string
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		switch string(event.Type) {
		case "payment_intent.succeeded":
			orderID, err := s.applyPaymentIntent(tx, event)
			if err == nil && orderID != "" {
				settledOrderID = orderID
			}
		case "payment_intent.processing":
			_, err = s.applyPaymentIntent(tx, event)
		case "payment_intent.payment_failed":
			_, err = s.applyPaymentIntent(tx, event)
		case "payment_intent.canceled":
			_, err = s.applyPaymentIntent(tx, event)
		case "payment_intent.requires_action":
			_, err = s.applyPaymentIntent(tx, event)
		case "charge.refunded":
			err = applyRefund(tx, event)
		case "account.updated":
			err = applyAccountUpdate(tx, event)
		default:
			slog.Debug("unhandled stripe event", "type", event.Type)
		}
		if err != nil {
			return err
		}
		return tx.Create(&models.StripeWebhookEvent{
			ID:          event.ID,
			Type:        string(event.Type),
			ProcessedAt: time.Now(),
		}).Error
	})
	if err != nil {
		return httpx.Internal(err)
	}

	s.settleIfCompleted(ctx, settledOrderID)
	return nil
}

// settleIfCompleted releases the provider share when an order is paid after it
// was already completed.
func (s *PaymentService) settleIfCompleted(ctx context.Context, orderID string) {
	if orderID == "" {
		return
	}
	var order models.Order
	if err := s.db.WithContext(ctx).First(&order, "id = ?", orderID).Error; err == nil && order.Status == models.OrderCompleted {
		if settleErr := s.SettleOrder(ctx, &order); settleErr != nil {
			slog.Error("failed to settle order after payment", "order_id", order.ID, "error", settleErr)
		}
	}
}

func (s *PaymentService) applyPaymentIntent(tx *gorm.DB, event stripe.Event) (string, error) {
	if event.Data == nil {
		return "", nil
	}
	var pi stripe.PaymentIntent
	if err := json.Unmarshal(event.Data.Raw, &pi); err != nil {
		return "", err
	}
	if pi.Metadata["store_order_id"] != "" {
		if s.storeIntent == nil {
			return "", nil
		}
		return "", s.storeIntent(tx, &pi)
	}
	return applyIntent(tx, &pi)
}

// applyIntent copies a PaymentIntent's state to its payment and order. It
// returns the order id when the payment is now paid.
func applyIntent(tx *gorm.DB, pi *stripe.PaymentIntent) (string, error) {
	var payment models.Payment
	err := tx.Where("stripe_payment_intent_id = ?", pi.ID).First(&payment).Error
	if errors.Is(err, gorm.ErrRecordNotFound) && pi.Metadata != nil {
		if orderID := pi.Metadata["order_id"]; orderID != "" {
			err = tx.Where("order_id = ?", orderID).First(&payment).Error
		}
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		slog.Warn("payment not found for stripe intent", "intent", pi.ID)
		return "", nil
	}
	if err != nil {
		return "", err
	}

	status := mapIntentStatus(string(pi.Status))
	updates := map[string]interface{}{
		"status":                   status,
		"stripe_payment_intent_id": pi.ID,
		"stripe_client_secret":     pi.ClientSecret,
	}
	if pi.LatestCharge != nil {
		updates["stripe_charge_id"] = pi.LatestCharge.ID
	}
	if pi.LastPaymentError != nil && pi.LastPaymentError.Msg != "" {
		updates["failure_message"] = pi.LastPaymentError.Msg
	}
	if status == models.PaymentPaid && payment.PaidAt == nil {
		updates["paid_at"] = time.Now()
	}
	// Read before Updates, which writes the new status into payment.
	wasPaid := payment.Status == models.PaymentPaid
	if err := tx.Model(&payment).Updates(updates).Error; err != nil {
		return "", err
	}
	if err := tx.Model(&models.Order{}).Where("id = ?", payment.OrderID).
		Update("payment_status", status).Error; err != nil {
		return "", err
	}
	if status == models.PaymentPaid {
		if !wasPaid {
			if err := startPaidOrder(tx, payment.OrderID, time.Now()); err != nil {
				return "", err
			}
		}
		return payment.OrderID, nil
	}
	return "", nil
}

func applyRefund(tx *gorm.DB, event stripe.Event) error {
	if event.Data == nil {
		return nil
	}
	var charge stripe.Charge
	if err := json.Unmarshal(event.Data.Raw, &charge); err != nil {
		return err
	}
	query := tx.Where("stripe_charge_id = ?", charge.ID)
	if charge.PaymentIntent != nil && charge.PaymentIntent.ID != "" {
		query = tx.Where("stripe_charge_id = ? OR stripe_payment_intent_id = ?", charge.ID, charge.PaymentIntent.ID)
	}
	var payment models.Payment
	if err := query.First(&payment).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	now := time.Now()
	if err := tx.Model(&payment).Updates(map[string]interface{}{
		"status":      models.PaymentRefunded,
		"refunded_at": now,
	}).Error; err != nil {
		return err
	}
	return tx.Model(&models.Order{}).Where("id = ?", payment.OrderID).
		Update("payment_status", models.PaymentRefunded).Error
}

func applyAccountUpdate(tx *gorm.DB, event stripe.Event) error {
	if event.Data == nil {
		return nil
	}
	var acct stripe.Account
	if err := json.Unmarshal(event.Data.Raw, &acct); err != nil {
		return err
	}
	return tx.Model(&models.ProviderProfile{}).Where("stripe_account_id = ?", acct.ID).
		Updates(map[string]interface{}{
			"stripe_onboarded":         acct.ChargesEnabled && acct.PayoutsEnabled,
			"stripe_details_submitted": acct.DetailsSubmitted,
		}).Error
}

// ---- helpers ----

func mapIntentStatus(status string) models.PaymentState {
	switch status {
	case "succeeded":
		return models.PaymentPaid
	case "processing":
		return models.PaymentProcessing
	case "requires_action", "requires_confirmation":
		return models.PaymentRequiresAction
	case "canceled":
		return models.PaymentCancelled
	case "requires_payment_method", "requires_capture":
		return models.PaymentPending
	default:
		return models.PaymentPending
	}
}

func marshalNextAction(next *stripe.PaymentIntentNextAction) json.RawMessage {
	if next == nil {
		return nil
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return nil
	}
	return raw
}

func stripeError(err error, fallback string) *httpx.Error {
	message := fallback
	var stripeErr *stripe.Error
	if errors.As(err, &stripeErr) && stripeErr.Msg != "" {
		message = stripeErr.Msg
	}
	return httpx.Wrap(err, http.StatusBadGateway, "stripe_error", message)
}

package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/stripe/stripe-go/v82"
	"github.com/stripe/stripe-go/v82/paymentintent"
	"github.com/stripe/stripe-go/v82/refund"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/security"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func slogWarnImage(productID, name string, err error) {
	slog.Warn("could not delete product image", "product_id", productID, "file", name, "error", err)
}

func newStoreOrderID() string {
	return "LJ-" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:8])
}

// ---- Cart ----

// purchasable explains why a product can't be bought now, or "".
func purchasable(p *models.Product, qty int) string {
	switch {
	case p == nil || p.DeletedAt.Valid || p.Status != models.ProductPublished:
		return "Produto indisponível"
	case p.Seller != nil && p.Seller.Status != models.SellerActive:
		return "Vendedor indisponível"
	case p.Stock <= 0:
		return "Sem estoque"
	case qty > p.Stock:
		return fmt.Sprintf("Só há %d em estoque", p.Stock)
	}
	return ""
}

func (s *StoreService) Cart(ctx context.Context, userID string) (*dto.Cart, error) {
	var items []models.CartItem
	err := s.db.WithContext(ctx).Where("user_id = ?", userID).Order("created_at ASC").
		Preload("Product", func(d *gorm.DB) *gorm.DB { return d.Unscoped() }).
		Preload("Product.Seller").Preload("Product.Category").Find(&items).Error
	if err != nil {
		return nil, httpx.Internal(err)
	}
	cart := &dto.Cart{Items: []dto.CartLine{}, CanCheckout: len(items) > 0}
	for _, it := range items {
		if it.Product == nil {
			continue
		}
		line := dto.CartLine{Product: dto.FromProduct(*it.Product), Quantity: it.Quantity, Problem: purchasable(it.Product, it.Quantity)}
		line.TotalCents = it.Product.PriceCents * int64(it.Quantity)
		if line.Problem != "" {
			cart.CanCheckout = false
		} else {
			cart.SubtotalCents += line.TotalCents
			cart.ItemCount += it.Quantity
		}
		cart.Items = append(cart.Items, line)
	}
	return cart, nil
}

// SetCartItem sets the quantity of a product in the cart; 0 removes it.
func (s *StoreService) SetCartItem(ctx context.Context, userID, productID string, qty int) (*dto.Cart, error) {
	if qty <= 0 {
		if err := s.db.WithContext(ctx).Where("user_id = ? AND product_id = ?", userID, productID).
			Delete(&models.CartItem{}).Error; err != nil {
			return nil, httpx.Internal(err)
		}
		return s.Cart(ctx, userID)
	}
	p, err := s.PublicProduct(ctx, productID)
	if err != nil {
		return nil, err
	}
	if problem := purchasable(p, qty); problem != "" {
		return nil, httpx.ValidationError(problem)
	}
	// Upsert: two quick taps on "add" can't both insert the same line.
	err = s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "product_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"quantity", "updated_at"}),
	}).Create(&models.CartItem{UserID: userID, ProductID: p.ID, Quantity: qty}).Error
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return s.Cart(ctx, userID)
}

func (s *StoreService) ClearCart(ctx context.Context, userID string) error {
	if err := s.db.WithContext(ctx).Where("user_id = ?", userID).Delete(&models.CartItem{}).Error; err != nil {
		return httpx.Internal(err)
	}
	return nil
}

// ---- Checkout ----

// Checkout turns the cart into an order: it reserves stock, splits the order
// per seller with each seller's commission, empties the cart and starts the
// Stripe payment. Stock returns if the order is cancelled.
func (s *StoreService) Checkout(ctx context.Context, userID string, req dto.CheckoutRequest) (*dto.StoreCheckout, error) {
	out, err := s.checkout(ctx, userID, req)
	if err != nil {
		// A repeat of a checkout that already went through (the cart is now
		// empty, or claimed by it) answers with that order.
		if existing := s.orderByIdempotencyKey(ctx, userID, req.IdempotencyKey); existing != nil {
			return s.StartPayment(ctx, userID, existing.ID, existing.PaymentMethod)
		}
	}
	return out, err
}

func (s *StoreService) checkout(ctx context.Context, userID string, req dto.CheckoutRequest) (*dto.StoreCheckout, error) {
	var address models.Address
	if err := s.db.WithContext(ctx).First(&address, "id = ? AND user_id = ?", req.AddressID, userID).Error; err != nil {
		return nil, httpx.ValidationError("endereço de entrega não encontrado")
	}
	if address.Country != models.BaseCountry {
		return nil, httpx.ValidationError("a loja só entrega no Brasil")
	}
	cart, err := s.Cart(ctx, userID)
	if err != nil {
		return nil, err
	}
	if len(cart.Items) == 0 {
		return nil, httpx.ValidationError("seu carrinho está vazio")
	}
	if !cart.CanCheckout {
		return nil, httpx.Conflict("alguns itens do carrinho estão indisponíveis; revise o carrinho")
	}

	order := models.StoreOrder{
		ID:             newStoreOrderID(),
		BuyerID:        userID,
		Status:         models.StoreOrderPendingPayment,
		PaymentMethod:  req.PaymentMethod,
		PaymentStatus:  models.PaymentPending,
		IdempotencyKey: idemKey(req.IdempotencyKey),
		ShippingAddress: models.ShippingAddress{
			Label: address.Label, Street: address.Street, Number: address.Number, Complement: address.Complement,
			District: address.District, City: address.City, State: address.State, Zip: address.Zip,
		},
	}
	bySeller := map[string]*models.SellerOrder{}
	sellerIDs := []string{}
	for _, line := range cart.Items {
		p := line.Product
		so := bySeller[p.Seller.ID]
		if so == nil {
			so = &models.SellerOrder{StoreOrderID: order.ID, SellerID: p.Seller.ID, Status: models.FulfillmentPending}
			bySeller[p.Seller.ID] = so
			sellerIDs = append(sellerIDs, p.Seller.ID)
		}
		image := ""
		if len(p.Images) > 0 {
			image = p.Images[0]
		}
		so.Items = append(so.Items, models.StoreOrderItem{
			ProductID: p.ID, ProductName: p.Name, SKU: p.SKU, Image: image,
			UnitPriceCents: p.PriceCents, Quantity: line.Quantity, TotalCents: line.TotalCents,
		})
		so.SubtotalCents += line.TotalCents
		order.SubtotalCents += line.TotalCents
	}
	order.TotalCents = order.SubtotalCents + order.ShippingCents

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Claim the cart first: of two checkouts sent together, the second waits
		// on these rows and then finds nothing to delete, so it reserves no stock.
		ids := make([]string, 0, len(cart.Items))
		for _, line := range cart.Items {
			ids = append(ids, line.Product.ID)
		}
		res := tx.Where("user_id = ? AND product_id IN ?", userID, ids).Delete(&models.CartItem{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != int64(len(ids)) {
			return httpx.Conflict("seu carrinho mudou durante a compra; revise e tente de novo")
		}
		for _, line := range cart.Items {
			res := tx.Model(&models.Product{}).
				Where("id = ? AND status = ? AND stock >= ?", line.Product.ID, models.ProductPublished, line.Quantity).
				Update("stock", gorm.Expr("stock - ?", line.Quantity))
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return httpx.Conflict(fmt.Sprintf("%q acabou de ficar sem estoque suficiente", line.Product.Name))
			}
		}
		if err := tx.Create(&order).Error; err != nil {
			return err
		}
		for _, id := range sellerIDs {
			so := bySeller[id]
			var seller models.Seller
			if err := tx.First(&seller, "id = ?", id).Error; err != nil {
				return err
			}
			so.CommissionCents = int64(math.Round(float64(so.SubtotalCents) * seller.CommissionPercent / 100))
			so.SellerAmountCents = so.SubtotalCents - so.CommissionCents
			if err := tx.Create(so).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, asHTTPError(err)
	}
	return s.StartPayment(ctx, userID, order.ID, req.PaymentMethod)
}

// orderByIdempotencyKey finds the buyer's order created with this key, if any.
func (s *StoreService) orderByIdempotencyKey(ctx context.Context, userID, key string) *models.StoreOrder {
	if key == "" {
		return nil
	}
	var order models.StoreOrder
	if err := s.db.WithContext(ctx).First(&order, "buyer_id = ? AND idempotency_key = ?", userID, key).Error; err != nil {
		return nil
	}
	return &order
}

// StartPayment creates (or reuses) the Stripe PaymentIntent of an unpaid order.
// Without Stripe configured the order stays pending and no secret is returned.
func (s *StoreService) StartPayment(ctx context.Context, userID, orderID string, method models.PaymentMethod) (*dto.StoreCheckout, error) {
	order, err := s.buyerOrder(ctx, userID, orderID)
	if err != nil {
		return nil, err
	}
	out := &dto.StoreCheckout{}
	if order.Status != models.StoreOrderPendingPayment {
		out.Order = dto.FromStoreOrder(*order)
		return out, nil
	}
	if !s.payments.cfg.StripeEnabled() {
		out.Order = dto.FromStoreOrder(*order)
		return out, nil
	}
	if order.StripePaymentIntentID != "" && order.PaymentMethod == method {
		pi, err := paymentintent.Get(order.StripePaymentIntentID, nil)
		if err == nil && (pi.Status == stripe.PaymentIntentStatusRequiresPaymentMethod ||
			pi.Status == stripe.PaymentIntentStatusRequiresConfirmation || pi.Status == stripe.PaymentIntentStatusRequiresAction) {
			out.Order = dto.FromStoreOrder(*order)
			out.ClientSecret = pi.ClientSecret
			out.PublishableKey = s.payments.cfg.StripePublishableKey
			return out, nil
		}
	}
	if order.StripePaymentIntentID != "" {
		if _, err := paymentintent.Cancel(order.StripePaymentIntentID, &stripe.PaymentIntentCancelParams{}); err != nil {
			slog.Warn("failed to cancel previous store payment intent", "intent", order.StripePaymentIntentID, "error", err)
		}
	}
	params := &stripe.PaymentIntentParams{
		Amount:      stripe.Int64(order.TotalCents),
		Currency:    stripe.String(s.payments.cfg.StripeCurrency),
		Description: stripe.String("Wash Home Loja - pedido " + order.ID),
		Metadata:    map[string]string{"store_order_id": order.ID, "buyer_id": order.BuyerID, "method": string(method)},
	}
	if method == models.PaymentMethodPix {
		params.PaymentMethodTypes = []*string{stripe.String("pix")}
	} else {
		params.PaymentMethodTypes = []*string{stripe.String("card")}
	}
	// Two pay requests sent together get the same intent, not two chargeable ones.
	params.SetIdempotencyKey(fmt.Sprintf("store-intent-%s-%s-%s", order.ID, method, order.StripePaymentIntentID))
	pi, err := paymentintent.New(params)
	if err != nil {
		return nil, stripeError(err, "não foi possível iniciar o pagamento")
	}
	if err := s.db.WithContext(ctx).Model(&models.StoreOrder{}).Where("id = ?", order.ID).Updates(map[string]any{
		"stripe_payment_intent_id": pi.ID,
		"stripe_client_secret":     pi.ClientSecret,
		"payment_method":           method,
		"payment_status":           mapIntentStatus(string(pi.Status)),
	}).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	order, err = s.buyerOrder(ctx, userID, orderID)
	if err != nil {
		return nil, err
	}
	out.Order = dto.FromStoreOrder(*order)
	out.ClientSecret = pi.ClientSecret
	out.PublishableKey = s.payments.cfg.StripePublishableKey
	return out, nil
}

// applyIntent copies a store PaymentIntent's state to its order. Called from
// the Stripe webhook and from SyncOrder.
func (s *StoreService) applyIntent(tx *gorm.DB, pi *stripe.PaymentIntent) error {
	var order models.StoreOrder
	err := tx.Where("stripe_payment_intent_id = ?", pi.ID).First(&order).Error
	if errors.Is(err, gorm.ErrRecordNotFound) && pi.Metadata != nil && pi.Metadata["store_order_id"] != "" {
		err = tx.First(&order, "id = ?", pi.Metadata["store_order_id"]).Error
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		slog.Warn("store order not found for stripe intent", "intent", pi.ID)
		return nil
	}
	if err != nil {
		return err
	}
	if order.StripePaymentIntentID != "" && order.StripePaymentIntentID != pi.ID {
		return nil // an older, replaced intent
	}
	status := mapIntentStatus(string(pi.Status))
	if status == models.PaymentPaid && order.Status == models.StoreOrderPendingPayment {
		// Compare-and-set: the webhook and the buyer's page may confirm the same
		// payment at once; only the one that flips the status counts the sales.
		res := tx.Model(&models.StoreOrder{}).Where("id = ? AND status = ?", order.ID, models.StoreOrderPendingPayment).
			Updates(map[string]any{"status": models.StoreOrderPaid, "paid_at": time.Now(), "payment_status": status})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		var items []models.StoreOrderItem
		if err := tx.Joins("JOIN seller_orders ON seller_orders.id = store_order_items.seller_order_id").
			Where("seller_orders.store_order_id = ?", order.ID).Find(&items).Error; err != nil {
			return err
		}
		for _, it := range items {
			if err := tx.Model(&models.Product{}).Unscoped().Where("id = ?", it.ProductID).
				Update("sold_count", gorm.Expr("sold_count + ?", it.Quantity)).Error; err != nil {
				return err
			}
		}
		return nil
	}
	// Other states only mirror Stripe; a paid or cancelled order keeps its status.
	return tx.Model(&models.StoreOrder{}).Where("id = ? AND status = ?", order.ID, models.StoreOrderPendingPayment).
		Update("payment_status", status).Error
}

// syncPayment refreshes an open intent from Stripe (sandbox without webhooks).
func (s *StoreService) syncPayment(ctx context.Context, order *models.StoreOrder) {
	if order.Status != models.StoreOrderPendingPayment || order.StripePaymentIntentID == "" || !s.payments.cfg.StripeEnabled() {
		return
	}
	pi, err := paymentintent.Get(order.StripePaymentIntentID, nil)
	if err != nil {
		slog.Warn("failed to refresh store payment intent", "intent", order.StripePaymentIntentID, "error", err)
		return
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return s.applyIntent(tx, pi) }); err != nil {
		slog.Error("failed to apply store payment intent", "intent", pi.ID, "error", err)
	}
}

// ---- Buyer orders ----

func preloadStoreOrder(q *gorm.DB) *gorm.DB {
	return q.Preload("Buyer").Preload("SellerOrders", func(d *gorm.DB) *gorm.DB { return d.Order("created_at ASC") }).
		Preload("SellerOrders.Seller").Preload("SellerOrders.Items")
}

func (s *StoreService) buyerOrder(ctx context.Context, userID, id string) (*models.StoreOrder, error) {
	var order models.StoreOrder
	if err := preloadStoreOrder(s.db.WithContext(ctx)).First(&order, "id = ? AND buyer_id = ?", id, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	return &order, nil
}

// BuyerOrder returns one of the buyer's orders, refreshing its payment first.
func (s *StoreService) BuyerOrder(ctx context.Context, userID, id string) (*models.StoreOrder, error) {
	order, err := s.buyerOrder(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if order.Status == models.StoreOrderPendingPayment && order.StripePaymentIntentID != "" {
		s.syncPayment(ctx, order)
		return s.buyerOrder(ctx, userID, id)
	}
	return order, nil
}

func (s *StoreService) BuyerOrders(ctx context.Context, userID string, page, pageSize int) ([]models.StoreOrder, int64, error) {
	var total int64
	q := s.db.WithContext(ctx).Model(&models.StoreOrder{}).Where("buyer_id = ?", userID)
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	var list []models.StoreOrder
	if err := preloadStoreOrder(q).Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	return list, total, nil
}

// CancelOrder cancels an order and returns its stock. Buyers cancel only
// unpaid orders; admins also cancel paid orders, refunding the payment.
func (s *StoreService) CancelOrder(ctx context.Context, userID string, admin bool, id string) (*models.StoreOrder, error) {
	var order models.StoreOrder
	q := s.db.WithContext(ctx)
	if !admin {
		q = q.Where("buyer_id = ?", userID)
	}
	if err := q.First(&order, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	s.syncPayment(ctx, &order) // a payment confirmed meanwhile changes what cancelling means

	now := time.Now()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Pessimistic lock: a second cancel or a delivery update of this order
		// waits here, then sees the new status; stock and refund happen once.
		if err := forUpdate(tx).First(&order, "id = ?", id).Error; err != nil {
			return err
		}
		switch order.Status {
		case models.StoreOrderCancelled:
			return nil
		case models.StoreOrderCompleted:
			return httpx.Conflict("pedidos entregues não podem ser cancelados")
		case models.StoreOrderPaid:
			if !admin {
				return httpx.Conflict("o pedido já foi pago; fale com o suporte para cancelar")
			}
			var shipped int64
			if err := tx.Model(&models.SellerOrder{}).
				Where("store_order_id = ? AND status IN ?", id, []models.FulfillmentStatus{models.FulfillmentShipped, models.FulfillmentDelivered}).
				Count(&shipped).Error; err != nil {
				return err
			}
			if shipped > 0 {
				return httpx.Conflict("há itens já enviados; cancele apenas as entregas pendentes")
			}
		}
		paid := order.Status == models.StoreOrderPaid
		var sellerOrders []models.SellerOrder
		if err := tx.Preload("Items").Where("store_order_id = ? AND status <> ?", id, models.FulfillmentCancelled).Find(&sellerOrders).Error; err != nil {
			return err
		}
		for _, so := range sellerOrders {
			if err := restock(tx, so.Items, paid); err != nil {
				return err
			}
		}
		if err := tx.Model(&models.SellerOrder{}).Where("store_order_id = ?", id).
			Update("status", models.FulfillmentCancelled).Error; err != nil {
			return err
		}
		updates := map[string]any{"status": models.StoreOrderCancelled, "cancelled_at": now, "payment_status": models.PaymentCancelled}
		if paid {
			updates["payment_status"] = models.PaymentRefunded
		}
		if err := tx.Model(&models.StoreOrder{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			return err
		}
		// Stripe last: if the refund fails the whole cancellation rolls back.
		if paid {
			return s.refund(order.StripePaymentIntentID, 0, "store-refund-"+order.ID)
		}
		if order.StripePaymentIntentID != "" && s.payments.cfg.StripeEnabled() {
			if _, err := paymentintent.Cancel(order.StripePaymentIntentID, &stripe.PaymentIntentCancelParams{}); err != nil {
				slog.Warn("failed to cancel store payment intent", "intent", order.StripePaymentIntentID, "error", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, asHTTPError(err)
	}
	var out models.StoreOrder
	if err := preloadStoreOrder(s.db.WithContext(ctx)).First(&out, "id = ?", id).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return &out, nil
}

// restock returns items to stock; sold says whether they were counted as sold.
func restock(tx *gorm.DB, items []models.StoreOrderItem, sold bool) error {
	for _, it := range items {
		updates := map[string]any{"stock": gorm.Expr("stock + ?", it.Quantity)}
		if sold {
			updates["sold_count"] = gorm.Expr("CASE WHEN sold_count >= ? THEN sold_count - ? ELSE 0 END", it.Quantity, it.Quantity)
		}
		if err := tx.Model(&models.Product{}).Unscoped().Where("id = ?", it.ProductID).Updates(updates).Error; err != nil {
			return err
		}
	}
	return nil
}

// refund returns amountCents (0 = everything) of a paid store order. key makes
// a retry return the first refund instead of refunding twice.
func (s *StoreService) refund(intentID string, amountCents int64, key string) error {
	if intentID == "" {
		return nil
	}
	if !s.payments.cfg.StripeEnabled() {
		return httpx.ServiceUnavailable("Stripe não configurado; não é possível reembolsar")
	}
	params := &stripe.RefundParams{PaymentIntent: stripe.String(intentID), Reason: stripe.String("requested_by_customer")}
	if amountCents > 0 {
		params.Amount = stripe.Int64(amountCents)
	}
	params.SetIdempotencyKey(key)
	if _, err := refund.New(params); err != nil {
		return stripeError(err, "não foi possível reembolsar o pagamento")
	}
	return nil
}

// ---- Seller side (admin and sponsor) ----

func (sc StoreScope) scopedSellerOrders(q *gorm.DB) *gorm.DB {
	if sc.Admin {
		return q
	}
	return q.Where("seller_orders.seller_id = ?", sc.SellerID)
}

// SellerOrders lists paid deliveries the scope ships (unpaid orders are not
// a sale yet). status filters by fulfillment status.
func (s *StoreService) SellerOrders(ctx context.Context, sc StoreScope, status string, page, pageSize int) ([]models.SellerOrder, int64, error) {
	q := sc.scopedSellerOrders(s.db.WithContext(ctx).Model(&models.SellerOrder{})).
		Joins("JOIN store_orders ON store_orders.id = seller_orders.store_order_id").
		Where("store_orders.status IN ?", []models.StoreOrderStatus{models.StoreOrderPaid, models.StoreOrderCompleted, models.StoreOrderCancelled}).
		Where("store_orders.paid_at IS NOT NULL")
	if status != "" {
		q = q.Where("seller_orders.status = ?", status)
	}
	var total int64
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	var list []models.SellerOrder
	err := q.Select("seller_orders.*").Preload("Seller").Preload("Items").Preload("StoreOrder.Buyer").
		Order("seller_orders.created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error
	if err != nil {
		return nil, 0, httpx.Internal(err)
	}
	return list, total, nil
}

func (s *StoreService) SellerOrder(ctx context.Context, sc StoreScope, id string) (*models.SellerOrder, error) {
	var so models.SellerOrder
	err := sc.scopedSellerOrders(s.db.WithContext(ctx).Model(&models.SellerOrder{})).
		Preload("Seller").Preload("Items").Preload("StoreOrder.Buyer").First(&so, "seller_orders.id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if !sc.Admin && (so.StoreOrder == nil || so.StoreOrder.PaidAt == nil) {
		return nil, httpx.NotFound("pedido não encontrado")
	}
	return &so, nil
}

// UpdateFulfillment moves a delivery forward (processing, shipped, delivered).
// Cancelling one seller's part is an admin action and refunds that part.
func (s *StoreService) UpdateFulfillment(ctx context.Context, sc StoreScope, id string, req dto.FulfillmentRequest) (*models.SellerOrder, error) {
	so, err := s.SellerOrder(ctx, sc, id)
	if err != nil {
		return nil, err
	}
	if req.Status == models.FulfillmentCancelled && !sc.Admin {
		return nil, httpx.Forbidden("para cancelar uma entrega, fale com a Wash Home")
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Pessimistic lock on the parent order: updates to any of its deliveries
		// run one at a time, so the last one to finish closes the order and a
		// cancel never races a buyer cancel or a second click.
		var order models.StoreOrder
		if err := forUpdate(tx).First(&order, "id = ?", so.StoreOrderID).Error; err != nil {
			return err
		}
		if err := tx.First(so, "id = ?", so.ID).Error; err != nil { // fresh status, read under the lock
			return err
		}
		if order.Status != models.StoreOrderPaid {
			return httpx.Conflict("só pedidos pagos e em andamento podem ser atualizados")
		}
		now := time.Now()
		updates := map[string]any{"status": req.Status}
		switch req.Status {
		case models.FulfillmentCancelled:
			if so.Status == models.FulfillmentShipped || so.Status == models.FulfillmentDelivered {
				return httpx.Conflict("a entrega já foi enviada")
			}
			if so.Status == models.FulfillmentCancelled {
				return nil
			}
		default:
			if !forwardStep(so.Status, req.Status) {
				return httpx.Conflict("essa mudança de status não é permitida")
			}
			if req.Status == models.FulfillmentShipped {
				updates["shipped_at"] = now
				if code := strings.TrimSpace(req.TrackingCode); code != "" {
					updates["tracking_code"] = code
				}
			}
			if req.Status == models.FulfillmentDelivered {
				updates["delivered_at"] = now
				if so.ShippedAt == nil {
					updates["shipped_at"] = now
				}
			}
		}
		if err := tx.Model(&models.SellerOrder{}).Where("id = ?", so.ID).Updates(updates).Error; err != nil {
			return err
		}
		if req.Status == models.FulfillmentCancelled {
			if err := tx.Preload("Items").First(so, "id = ?", so.ID).Error; err != nil {
				return err
			}
			if err := restock(tx, so.Items, true); err != nil {
				return err
			}
		}
		if err := settleStoreOrder(tx, so.StoreOrderID); err != nil {
			return err
		}
		if req.Status == models.FulfillmentCancelled {
			return s.refund(order.StripePaymentIntentID, so.SubtotalCents, "store-refund-"+so.ID)
		}
		return nil
	})
	if err != nil {
		return nil, asHTTPError(err)
	}
	return s.SellerOrder(ctx, sc, id)
}

// forwardStep allows moving forward, skipping steps (pending → shipped).
func forwardStep(from, to models.FulfillmentStatus) bool {
	rank := map[models.FulfillmentStatus]int{
		models.FulfillmentPending: 0, models.FulfillmentProcessing: 1, models.FulfillmentShipped: 2, models.FulfillmentDelivered: 3,
	}
	f, okF := rank[from]
	t, okT := rank[to]
	return okF && okT && t > f
}

// settleStoreOrder closes the order when every delivery ended: completed if
// something was delivered, cancelled if everything was cancelled.
func settleStoreOrder(tx *gorm.DB, orderID string) error {
	var parts []models.SellerOrder
	if err := tx.Where("store_order_id = ?", orderID).Find(&parts).Error; err != nil {
		return err
	}
	delivered, cancelled := 0, 0
	for _, p := range parts {
		switch p.Status {
		case models.FulfillmentDelivered:
			delivered++
		case models.FulfillmentCancelled:
			cancelled++
		}
	}
	if delivered+cancelled < len(parts) {
		return nil
	}
	updates := map[string]any{"status": models.StoreOrderCompleted}
	if delivered == 0 {
		updates = map[string]any{"status": models.StoreOrderCancelled, "cancelled_at": time.Now(), "payment_status": models.PaymentRefunded}
	}
	return tx.Model(&models.StoreOrder{}).Where("id = ?", orderID).Updates(updates).Error
}

// AdminOrders lists every store order (any status) for the admin panel.
func (s *StoreService) AdminOrders(ctx context.Context, status, text string, page, pageSize int) ([]models.StoreOrder, int64, error) {
	q := s.db.WithContext(ctx).Model(&models.StoreOrder{})
	if status != "" {
		q = q.Where("store_orders.status = ?", status)
	}
	if text = strings.TrimSpace(text); text != "" {
		p := likePattern(text)
		q = q.Joins("JOIN users ON users.id = store_orders.buyer_id").
			Where(`(LOWER(store_orders.id) LIKE ? ESCAPE '\' OR LOWER(users.name) LIKE ? ESCAPE '\' OR LOWER(users.email) LIKE ? ESCAPE '\')`, p, p, p)
	}
	var total int64
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	var list []models.StoreOrder
	err := preloadStoreOrder(q.Select("store_orders.*")).Order("store_orders.created_at DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error
	if err != nil {
		return nil, 0, httpx.Internal(err)
	}
	return list, total, nil
}

func (s *StoreService) AdminOrder(ctx context.Context, id string) (*models.StoreOrder, error) {
	var order models.StoreOrder
	if err := preloadStoreOrder(s.db.WithContext(ctx)).First(&order, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	s.syncPayment(ctx, &order)
	if err := preloadStoreOrder(s.db.WithContext(ctx)).First(&order, "id = ?", id).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return &order, nil
}

// ---- Sellers ----

func (s *StoreService) Sellers(ctx context.Context) ([]dto.Seller, error) {
	var sellers []models.Seller
	if err := s.db.WithContext(ctx).Order("kind DESC, name ASC").Find(&sellers).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	out := make([]dto.Seller, 0, len(sellers))
	for _, sel := range sellers {
		d := dto.FromSeller(sel)
		s.db.WithContext(ctx).Model(&models.Product{}).Where("seller_id = ?", sel.ID).Count(&d.ProductCount)
		var members []models.SellerMember
		s.db.WithContext(ctx).Preload("User").Where("seller_id = ?", sel.ID).Find(&members)
		for _, m := range members {
			if m.User != nil {
				d.Members = append(d.Members, dto.FromUser(*m.User))
			}
		}
		out = append(out, d)
	}
	return out, nil
}

func applySellerInput(sel *models.Seller, in dto.SellerInput) {
	if in.Name != nil {
		sel.Name = strings.TrimSpace(*in.Name)
	}
	if in.Email != nil {
		sel.Email = strings.TrimSpace(strings.ToLower(*in.Email))
	}
	if in.Phone != nil {
		sel.Phone = strings.TrimSpace(*in.Phone)
	}
	if in.Document != nil {
		sel.Document = strings.TrimSpace(*in.Document)
	}
	if in.Status != nil {
		sel.Status = *in.Status
	}
	if in.CommissionPercent != nil {
		sel.CommissionPercent = *in.CommissionPercent
	}
	if in.Plan != nil {
		sel.Plan = strings.TrimSpace(*in.Plan)
	}
}

// CreateSponsor registers a sponsor seller and the sponsor account that
// manages it.
func (s *StoreService) CreateSponsor(ctx context.Context, req dto.CreateSellerRequest) (*dto.Seller, error) {
	if req.Name == nil || strings.TrimSpace(*req.Name) == "" {
		return nil, httpx.ValidationError("informe o nome do patrocinador")
	}
	email := strings.TrimSpace(strings.ToLower(req.OwnerEmail))
	var taken int64
	s.db.WithContext(ctx).Model(&models.User{}).Where("LOWER(email) = ?", email).Count(&taken)
	if taken > 0 {
		return nil, httpx.Conflict("já existe uma conta com o e-mail do responsável")
	}
	hash, err := security.HashPassword(req.OwnerPassword)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	seller := models.Seller{Kind: models.SellerSponsor, Status: models.SellerActive, CommissionPercent: 10}
	applySellerInput(&seller, req.SellerInput)
	seller.Slug = uniqueSlug(seller.Name)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&seller).Error; err != nil {
			return err
		}
		user := models.User{
			Name: strings.TrimSpace(req.OwnerName), Email: email, PasswordHash: hash,
			Role: models.RoleSponsor, EmailVerified: true, Status: models.UserStatusActive,
		}
		if err := tx.Create(&user).Error; err != nil {
			return err
		}
		return tx.Create(&models.SellerMember{UserID: user.ID, SellerID: seller.ID}).Error
	})
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return s.sellerDTO(ctx, seller.ID)
}

func (s *StoreService) UpdateSeller(ctx context.Context, id string, in dto.SellerInput) (*dto.Seller, error) {
	var seller models.Seller
	if err := s.db.WithContext(ctx).First(&seller, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("vendedor não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	applySellerInput(&seller, in)
	if seller.Kind == models.SellerPlatform && seller.Status != models.SellerActive {
		return nil, httpx.ValidationError("a Wash Home não pode ser suspensa como vendedora")
	}
	if strings.TrimSpace(seller.Name) == "" {
		return nil, httpx.ValidationError("informe o nome do vendedor")
	}
	if err := s.db.WithContext(ctx).Save(&seller).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return s.sellerDTO(ctx, id)
}

func (s *StoreService) sellerDTO(ctx context.Context, id string) (*dto.Seller, error) {
	list, err := s.Sellers(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, httpx.NotFound("vendedor não encontrado")
}

// ---- Dashboards ----

// Stats summarizes sales of the scope over [from, to). Sales are paid
// deliveries that were not cancelled.
func (s *StoreService) Stats(ctx context.Context, sc StoreScope, from, to time.Time) (*dto.StoreStats, error) {
	out := &dto.StoreStats{Series: []dto.SalesPoint{}, TopProducts: []dto.TopProduct{}}
	sales := func() *gorm.DB {
		return sc.scopedSellerOrders(s.db.WithContext(ctx).Model(&models.SellerOrder{})).
			Joins("JOIN store_orders ON store_orders.id = seller_orders.store_order_id").
			Where("store_orders.paid_at >= ? AND store_orders.paid_at < ?", from, to).
			Where("seller_orders.status <> ?", models.FulfillmentCancelled)
	}
	var totals struct {
		Orders     int64
		Revenue    int64
		Commission int64
		Net        int64
	}
	if err := sales().Select(`COUNT(DISTINCT seller_orders.store_order_id) AS orders,
		COALESCE(SUM(seller_orders.subtotal_cents), 0) AS revenue,
		COALESCE(SUM(seller_orders.commission_cents), 0) AS commission,
		COALESCE(SUM(seller_orders.seller_amount_cents), 0) AS net`).Scan(&totals).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	out.Orders, out.RevenueCents, out.CommissionCents, out.NetCents = totals.Orders, totals.Revenue, totals.Commission, totals.Net
	if out.Orders > 0 {
		out.AverageCents = out.RevenueCents / out.Orders
	}

	var rows []struct {
		ProductID string
		Name      string
		Quantity  int64
		Revenue   int64
	}
	if err := sales().Joins("JOIN store_order_items ON store_order_items.seller_order_id = seller_orders.id").
		Select("store_order_items.product_id AS product_id, MAX(store_order_items.product_name) AS name, SUM(store_order_items.quantity) AS quantity, SUM(store_order_items.total_cents) AS revenue").
		Group("store_order_items.product_id").Scan(&rows).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Quantity > rows[j].Quantity })
	for i, r := range rows {
		out.ItemsSold += r.Quantity
		if i < 5 {
			out.TopProducts = append(out.TopProducts, dto.TopProduct{ProductID: r.ProductID, Name: r.Name, Quantity: r.Quantity, RevenueCents: r.Revenue})
		}
	}

	// Daily series, filled in Go to stay portable across SQLite and Postgres.
	var paid []struct {
		StoreOrderID  string
		PaidAt        time.Time
		SubtotalCents int64
	}
	if err := sales().Select("seller_orders.store_order_id AS store_order_id, store_orders.paid_at AS paid_at, seller_orders.subtotal_cents AS subtotal_cents").
		Scan(&paid).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	byDay := map[string]*dto.SalesPoint{}
	seen := map[string]bool{}
	for d := from; d.Before(to); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		p := &dto.SalesPoint{Date: key}
		byDay[key] = p
		out.Series = append(out.Series, dto.SalesPoint{Date: key})
	}
	for _, r := range paid {
		key := r.PaidAt.In(from.Location()).Format("2006-01-02")
		p := byDay[key]
		if p == nil {
			continue
		}
		p.RevenueCents += r.SubtotalCents
		if !seen[r.StoreOrderID+key] {
			seen[r.StoreOrderID+key] = true
			p.Orders++
		}
	}
	for i := range out.Series {
		out.Series[i] = *byDay[out.Series[i].Date]
	}

	pending := sc.scopedSellerOrders(s.db.WithContext(ctx).Model(&models.SellerOrder{})).
		Joins("JOIN store_orders ON store_orders.id = seller_orders.store_order_id").
		Where("store_orders.status = ?", models.StoreOrderPaid).
		Where("seller_orders.status IN ?", []models.FulfillmentStatus{models.FulfillmentPending, models.FulfillmentProcessing})
	pending.Count(&out.PendingShipment)

	products := func() *gorm.DB { return sc.scoped(s.db.WithContext(ctx).Model(&models.Product{})) }
	products().Count(&out.Products)
	products().Where("products.status = ?", models.ProductPublished).Count(&out.Published)
	products().Where("products.status = ? AND products.stock <= 5", models.ProductPublished).Count(&out.LowStock)
	products().Where("products.status = ?", models.ProductPendingReview).Count(&out.AwaitingReview)
	return out, nil
}

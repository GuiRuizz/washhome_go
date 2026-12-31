package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
)

// Detail orders: the customer asks the shop they chose for a quote; the shop
// has ShopReplyWindow to quote (or decline); the quote is valid for
// QuoteWindow, during which the customer approves it by paying. Then the shop
// picks the car up, works on it and brings it back.
const (
	ShopReplyWindow = 10 * time.Minute
	QuoteWindow     = 30 * time.Minute
)

// CreateDetail asks a shop for a quote. Nothing is charged yet: the prices are
// zero until the shop quotes.
func (s *OrderService) CreateDetail(ctx context.Context, customerID string, req dto.CreateDetailOrderRequest) (*models.Order, error) {
	if order := s.byIdempotencyKey(ctx, customerID, req.IdempotencyKey); order != nil {
		return order, nil
	}
	var shop models.DetailShop
	if err := s.db.WithContext(ctx).Preload("User.Provider").
		First(&shop, "id = ? AND status = ?", req.ShopID, models.DetailShopApproved).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("loja não encontrada")
		}
		return nil, httpx.Internal(err)
	}
	if shop.UserID == customerID {
		return nil, httpx.ValidationError("você não pode pedir orçamento para a sua própria loja")
	}
	if shop.User == nil || shop.User.Provider == nil || !shop.User.Provider.IsAvailable || shop.User.Provider.PixKey == "" {
		return nil, httpx.Conflict("esta loja não está atendendo agora; escolha outra")
	}
	var address models.Address
	if err := s.db.WithContext(ctx).First(&address, "id = ? AND user_id = ?", req.AddressID, customerID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("endereço não encontrado")
		}
		return nil, httpx.Internal(err)
	}

	if address.Country != models.BaseCountry {
		return nil, httpx.ValidationError("o detail só está disponível no Brasil")
	}

	items := make([]models.OrderItem, 0, len(req.Items))
	for i, line := range req.Items {
		id := line.VehicleID
		for _, it := range items {
			if it.VehicleID == id {
				return nil, httpx.ValidationError("o mesmo carro foi adicionado duas vezes")
			}
		}
		var vehicle models.Vehicle
		if err := s.db.WithContext(ctx).First(&vehicle, "id = ? AND user_id = ?", id, customerID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, httpx.NotFound("veículo não encontrado")
			}
			return nil, httpx.Internal(err)
		}
		addOns, err := s.detailAddOns(ctx, line.AddOnIDs, vehicle.Type)
		if err != nil {
			return nil, err
		}
		items = append(items, models.OrderItem{Position: i, VehicleID: vehicle.ID, ServiceID: models.ServiceDetail, VehicleType: vehicle.Type, AddOns: addOns})
	}

	loc, err := customerLocation(req.TimeZone)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	pickupAt := req.PickupAt.Time
	if pickupAt.IsZero() {
		return nil, httpx.ValidationError("informe quando a loja deve buscar o carro")
	}
	if !pickupAt.After(now) {
		return nil, httpx.ValidationError("a busca deve ser para o futuro")
	}
	if pickupAt.In(loc).Weekday() == time.Sunday {
		return nil, httpx.ValidationError("não atendemos aos domingos")
	}
	if !shop.OpenAt(pickupAt.In(loc)) {
		return nil, httpx.ValidationError(fmt.Sprintf("a loja busca carros das %s às %s; escolha outro horário", shop.OpensAt, shop.ClosesAt))
	}
	near, err := pickupsNear(ctx, s.db, pickupAt)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if near[shop.ID] >= shop.Drivers {
		return nil, httpx.Conflict("a loja já tem uma busca perto deste horário; escolha outro horário ou outra loja")
	}
	picked, err := pickShopServices(shop, req.Services)
	if err != nil {
		return nil, err
	}
	coupon, err := s.couponFor(ctx, customerID, req.CouponCode)
	if err != nil {
		return nil, err
	}

	completionCode, err := newCompletionCode()
	if err != nil {
		return nil, httpx.Internal(err)
	}
	respondBy := now.Add(ShopReplyWindow).UTC()
	order := models.Order{
		ID:             newOrderCode(),
		CompletionCode: completionCode,
		CustomerID:     customerID,
		ProviderID:     &shop.UserID,
		ShopID:         &shop.ID,
		VehicleID:      items[0].VehicleID,
		AddressID:      address.ID,
		ServiceID:      models.ServiceDetail,
		Kind:           models.OrderDetail,
		Status:         models.OrderQuoteRequested,
		RespondBy:      &respondBy,
		PaymentMethod:  req.PaymentMethod,
		PaymentStatus:  models.PaymentPending,
		ScheduledAt:    pickupAt,
		Notes:          strings.TrimSpace(req.Notes),
		DetailServices: picked,
		IdempotencyKey: idemKey(req.IdempotencyKey),
	}
	if coupon != nil {
		order.CouponCode = &coupon.Code
	}
	return s.insert(ctx, customerID, req.IdempotencyKey, &order, items, coupon)
}

// pickShopServices keeps the options the customer picked, each one of the
// shop's, without repeats.
func pickShopServices(shop models.DetailShop, names []string) ([]string, error) {
	picked := make([]string, 0, len(names))
	for _, name := range names {
		if !slices.Contains(shop.Services, name) {
			return nil, httpx.ValidationError("a loja não oferece \"" + name + "\"")
		}
		if !slices.Contains(picked, name) {
			picked = append(picked, name)
		}
	}
	return picked, nil
}

// detailAddOns snapshots the catalog add-ons asked for on a car, at no price:
// the shop quotes them with the car.
func (s *OrderService) detailAddOns(ctx context.Context, ids []string, vehicleType string) ([]models.OrderAddOn, error) {
	addOns := make([]models.OrderAddOn, 0, len(ids))
	for _, id := range ids {
		var addOn models.AddOn
		if err := s.db.WithContext(ctx).First(&addOn, "id = ? AND active = ?", id, true).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, httpx.NotFound("adicional não encontrado")
			}
			return nil, httpx.Internal(err)
		}
		if !models.FitsVehicle(addOn.ID, vehicleType) {
			return nil, httpx.ValidationError(addOn.Name + " não é feita em moto")
		}
		for _, a := range addOns {
			if a.AddOnID == id {
				return nil, httpx.ValidationError("o mesmo adicional foi escolhido duas vezes")
			}
		}
		addOns = append(addOns, models.OrderAddOn{AddOnID: addOn.ID, Name: addOn.Name})
	}
	return addOns, nil
}

// loadDetail reads a detail order with its cars.
func (s *OrderService) loadDetail(ctx context.Context, orderID string) (*models.Order, error) {
	var order models.Order
	if err := s.db.WithContext(ctx).Preload("Items").First(&order, "id = ?", orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if order.Kind != models.OrderDetail {
		return nil, httpx.Conflict("este pedido não é de detail")
	}
	return &order, nil
}

// QuoteDetail prices every car of a detail order. The Washer says what they want to
// receive for each car; the customer pays that plus the platform fee, minus
// their coupon (which, as in every order, lowers the Washer's share too).
func (s *OrderService) QuoteDetail(ctx context.Context, providerID, orderID string, req dto.QuoteRequest) (*models.Order, error) {
	order, err := s.loadDetail(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if err := ensureAssignedProvider(*order, providerID); err != nil {
		return nil, err
	}
	if order.Status != models.OrderQuoteRequested {
		return nil, httpx.Conflict("este pedido não está aguardando orçamento")
	}
	now := time.Now()
	if order.RespondBy != nil && !order.RespondBy.After(now) {
		return nil, httpx.Conflict("o prazo para orçar este pedido terminou")
	}
	if err := RequirePixKey(ctx, s.db, providerID); err != nil {
		return nil, err
	}

	amounts := make(map[string]int64, len(req.Items))
	for _, it := range req.Items {
		amounts[it.ItemID] = it.AmountCents
	}
	if len(amounts) != len(order.Items) {
		return nil, httpx.ValidationError("informe o valor de cada carro do pedido")
	}
	prices := make(map[string]int64, len(order.Items))
	var priceCents int64
	for _, item := range order.Items {
		amount, ok := amounts[item.ID]
		if !ok {
			return nil, httpx.ValidationError("informe o valor de cada carro do pedido")
		}
		prices[item.ID] = s.payment.PriceFor(amount)
		priceCents += prices[item.ID]
	}
	var coupon *models.Coupon
	if order.CouponCode != nil {
		coupon = &models.Coupon{}
		// Checked when the order was made; a coupon switched off since still counts.
		if err := s.db.WithContext(ctx).First(coupon, "code = ?", *order.CouponCode).Error; err != nil {
			return nil, httpx.Internal(err)
		}
	}
	discountCents, totalCents := applyCoupon(priceCents, order.Currency, coupon)

	validUntil := now.Add(QuoteWindow).UTC()
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.Order{}).Where("id = ? AND status = ?", order.ID, models.OrderQuoteRequested).
			Updates(map[string]interface{}{
				"status":         models.OrderQuoted,
				"price_cents":    priceCents,
				"discount_cents": discountCents,
				"total_cents":    totalCents,
				"quote_notes":    strings.TrimSpace(req.Notes),
				"quote_days":     req.Days,
				"quoted_at":      now,
				"respond_by":     validUntil,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errChanged
		}
		for id, price := range prices {
			if err := tx.Model(&models.OrderItem{}).Where("id = ?", id).Update("price_cents", price).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		var appErr *httpx.Error
		if errors.As(err, &appErr) {
			return nil, appErr
		}
		return nil, httpx.Internal(err)
	}
	return s.Get(ctx, providerID, models.RoleProvider, order.ID)
}

// Decline lets the shop turn down a quote request, saying why.
func (s *OrderService) Decline(ctx context.Context, providerID, orderID, reason string) (*models.Order, error) {
	order, err := s.loadDetail(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if err := ensureAssignedProvider(*order, providerID); err != nil {
		return nil, err
	}
	if order.Status != models.OrderQuoteRequested {
		return nil, httpx.Conflict("só é possível recusar um pedido que aguarda orçamento")
	}
	res := s.db.WithContext(ctx).Model(&models.Order{}).
		Where("id = ? AND status = ?", order.ID, models.OrderQuoteRequested).
		Updates(map[string]interface{}{
			"status":              models.OrderCancelled,
			"cancelled_at":        time.Now(),
			"cancellation_reason": fmt.Sprintf("A loja recusou o pedido: %s", strings.TrimSpace(reason)),
		})
	if res.Error != nil {
		return nil, httpx.Internal(res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, errChanged
	}
	return s.Get(ctx, providerID, models.RoleProvider, order.ID)
}

// RequestReturn is the customer asking for the car back after the pickup. The
// order can no longer be cancelled: the shop brings the car back, completes
// with the customer's code and is paid as usual, with no refund.
func (s *OrderService) RequestReturn(ctx context.Context, customerID, orderID string) (*models.Order, error) {
	order, err := s.loadDetail(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if order.CustomerID != customerID {
		return nil, httpx.Forbidden("você não tem acesso a este pedido")
	}
	switch order.Status {
	case models.OrderPickingUp, models.OrderAtShop:
	case models.OrderDelivering:
		return nil, httpx.Conflict("o carro já está a caminho")
	default:
		return nil, httpx.Conflict("só é possível pedir o carro de volta depois que a loja o buscou")
	}
	res := s.db.WithContext(ctx).Model(&models.Order{}).
		Where("id = ? AND status = ?", order.ID, order.Status).
		Updates(map[string]interface{}{"status": models.OrderDelivering, "return_requested_at": time.Now()})
	if res.Error != nil {
		return nil, httpx.Internal(res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, errChanged
	}
	return s.Get(ctx, customerID, models.RoleCustomer, order.ID)
}

// startPaidOrder runs when an order's payment succeeds: an on-demand order
// starts its 5 minutes for a Washer and a quoted detail order is approved.
func startPaidOrder(tx *gorm.DB, orderID string, paidAt time.Time) error {
	if err := startOnDemandClock(tx, orderID, paidAt); err != nil {
		return err
	}
	return tx.Model(&models.Order{}).
		Where("id = ? AND kind = ? AND status = ?", orderID, models.OrderDetail, models.OrderQuoted).
		Updates(map[string]interface{}{"status": models.OrderAccepted, "accepted_at": paidAt, "respond_by": nil}).Error
}

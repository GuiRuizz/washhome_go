package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/pricing"
	"gorm.io/gorm"
)

type OrderService struct {
	db      *gorm.DB
	payment *PaymentService
	catalog *CatalogService
}

func NewOrderService(db *gorm.DB, payment *PaymentService, catalog *CatalogService) *OrderService {
	return &OrderService{db: db, payment: payment, catalog: catalog}
}

// Create calculates prices on the server and persists the order with its cars
// (items) and their add-ons. Prices are in cents to avoid floating point
// errors; the total is the sum of the items, minus the coupon.
var errCouponExhausted = errors.New("coupon exhausted")

func (s *OrderService) Create(ctx context.Context, customerID string, req dto.CreateOrderRequest) (*models.Order, error) {
	if order := s.byIdempotencyKey(ctx, customerID, req.IdempotencyKey); order != nil {
		return order, nil
	}
	if req.PaymentMethod == models.PaymentMethodCash {
		return nil, httpx.ValidationError("pagamento em dinheiro não é mais aceito; pague com cartão ou Pix")
	}
	lines := req.Items
	if len(lines) == 0 && req.VehicleID != "" {
		// Single-car request from clients that don't send items.
		lines = []dto.OrderItemRequest{{VehicleID: req.VehicleID, ServiceID: req.ServiceID, AddOnIDs: req.AddOnIDs}}
	}
	quote, err := s.price(ctx, customerID, req.AddressID, lines, req.CouponCode)
	if err != nil {
		return nil, err
	}
	country, items, coupon := quote.country, quote.items, quote.coupon
	if country.Currency != models.BaseCurrency && req.PaymentMethod == models.PaymentMethodPix {
		return nil, errPixOnlyBRL
	}
	// The customer agreed to the total they saw, not to one an administrator
	// saved a moment ago. Older apps don't send it, and only know prices in BRL.
	if req.ExpectedTotalCents == nil && country.Code != models.BaseCountry {
		return nil, httpx.ValidationError("atualize o aplicativo para pedir uma lavagem neste país")
	}
	if req.ExpectedTotalCents != nil && (*req.ExpectedTotalCents != quote.totalCents || !strings.EqualFold(req.ExpectedCurrency, country.Currency)) {
		return nil, httpx.NewError(http.StatusConflict, "price_changed", "o preço mudou; confira o novo valor antes de confirmar")
	}

	kind := req.Kind
	if kind == "" {
		kind = models.OrderScheduled
	}
	loc, err := customerLocation(req.TimeZone)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	scheduledAt := req.ScheduledAt.Time
	if kind == models.OrderOnDemand {
		scheduledAt = now
	} else if scheduledAt.IsZero() {
		return nil, httpx.ValidationError("informe o horário do agendamento")
	}
	if kind == models.OrderScheduled && !scheduledAt.After(now) {
		return nil, httpx.ValidationError("o agendamento deve ser para o futuro")
	}
	if scheduledAt.In(loc).Weekday() == time.Sunday {
		return nil, httpx.ValidationError("não atendemos aos domingos")
	}

	// An on-demand order gets its real 5 minutes once paid (startOnDemandClock);
	// until then this is how long the customer has to pay.
	respondBy := now.Add(OnDemandWindow).UTC()
	if kind == models.OrderScheduled {
		respondBy = ScheduledRespondBy(now, scheduledAt, loc)
	}

	completionCode, err := newCompletionCode()
	if err != nil {
		return nil, httpx.Internal(err)
	}
	order := models.Order{
		ID:             newOrderCode(),
		CompletionCode: completionCode,
		CustomerID:     customerID,
		VehicleID:      items[0].VehicleID,
		AddressID:      req.AddressID,
		ServiceID:      items[0].ServiceID,
		Status:         models.OrderRequested,
		PaymentMethod:  req.PaymentMethod,
		PaymentStatus:  models.PaymentPending,
		ScheduledAt:    scheduledAt,
		Kind:           kind,
		RespondBy:      &respondBy,
		PriceCents:     quote.priceCents,
		DiscountCents:  quote.discountCents,
		TotalCents:     quote.totalCents,
		Country:        country.Code,
		Currency:       country.Currency,
		Rate:           country.Rate,
		Factor:         country.Factor,
		Notes:          req.Notes,
		IdempotencyKey: idemKey(req.IdempotencyKey),
	}
	if coupon != nil {
		order.CouponCode = &coupon.Code
	}
	return s.insert(ctx, customerID, req.IdempotencyKey, &order, items, coupon)
}

var errPixOnlyBRL = httpx.ValidationError("o Pix só está disponível no Brasil; pague com cartão")

// orderPrice is an order priced for the country of its address.
type orderPrice struct {
	country                               models.Country
	items                                 []models.OrderItem
	coupon                                *models.Coupon
	priceCents, discountCents, totalCents int64
}

func (s *OrderService) price(ctx context.Context, customerID, addressID string, lines []dto.OrderItemRequest, couponCode string) (*orderPrice, error) {
	var address models.Address
	if err := s.db.WithContext(ctx).First(&address, "id = ? AND user_id = ?", addressID, customerID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("endereço não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	country, err := activeCountry(ctx, s.db, address.Country)
	if err != nil {
		return nil, err
	}
	out := &orderPrice{country: country}
	if out.items, err = s.priceItems(ctx, customerID, country, lines); err != nil {
		return nil, err
	}
	for _, item := range out.items {
		out.priceCents += item.PriceCents
	}
	if out.coupon, err = s.couponFor(ctx, customerID, couponCode); err != nil {
		return nil, err
	}
	out.discountCents, out.totalCents = applyCoupon(out.priceCents, country.Currency, out.coupon)
	return out, nil
}

// Quote prices an order as Create would, for the customer to see it first.
func (s *OrderService) Quote(ctx context.Context, customerID string, req dto.OrderQuoteRequest) (*dto.OrderQuote, error) {
	p, err := s.price(ctx, customerID, req.AddressID, req.Items, req.CouponCode)
	if err != nil {
		return nil, err
	}
	out := &dto.OrderQuote{Country: p.country.Code, Currency: p.country.Currency, Items: make([]int64, len(p.items)),
		SubtotalCents: p.priceCents, DiscountCents: p.discountCents, TotalCents: p.totalCents}
	for i, item := range p.items {
		out.Items[i] = item.PriceCents
	}
	return out, nil
}

// couponFor checks the coupon a customer typed (nil when none): valid, and
// not used by them yet. A cancelled or expired order gives it back.
func (s *OrderService) couponFor(ctx context.Context, customerID, code string) (*models.Coupon, error) {
	if strings.TrimSpace(code) == "" {
		return nil, nil
	}
	coupon, err := s.catalog.FindCoupon(ctx, code)
	if err != nil {
		return nil, err
	}
	if coupon == nil {
		return nil, httpx.ValidationError("Cupom inválido")
	}
	var used int64
	if err := s.db.WithContext(ctx).Model(&models.Order{}).
		Where("customer_id = ? AND coupon_code = ? AND status NOT IN ?", customerID, coupon.Code,
			[]models.OrderStatus{models.OrderCancelled, models.OrderExpired}).
		Count(&used).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	if used > 0 {
		return nil, httpx.ValidationError("você já usou este cupom")
	}
	return coupon, nil
}

// applyCoupon returns the discount and the total of a price.
func applyCoupon(priceCents int64, currency string, coupon *models.Coupon) (discountCents, totalCents int64) {
	if coupon != nil {
		discountCents = pricing.Discount(priceCents, coupon.Percent, currency)
	}
	return discountCents, max(priceCents-discountCents, 0)
}

// insert saves a new order with its cars and their add-ons and takes one use
// of its coupon, all or nothing.
func (s *OrderService) insert(ctx context.Context, customerID, idempotencyKey string, order *models.Order, items []models.OrderItem, coupon *models.Coupon) (*models.Order, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(order).Error; err != nil {
			return err
		}
		for i := range items {
			items[i].OrderID = order.ID
			addOns := items[i].AddOns
			items[i].AddOns = nil
			if err := tx.Create(&items[i]).Error; err != nil {
				return err
			}
			for j := range addOns {
				addOns[j].OrderID, addOns[j].OrderItemID = order.ID, &items[i].ID
			}
			if len(addOns) > 0 {
				if err := tx.Create(&addOns).Error; err != nil {
					return err
				}
			}
		}
		if coupon != nil {
			// Conditional, so two orders at once can't go past the coupon's limit.
			res := tx.Model(&models.Coupon{}).Where("id = ? AND (max_uses = 0 OR used_count < max_uses)", coupon.ID).
				Update("used_count", gorm.Expr("used_count + 1"))
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return errCouponExhausted
			}
		}
		return nil
	})
	if errors.Is(err, errCouponExhausted) {
		return nil, httpx.ValidationError("cupom esgotado")
	}
	if err != nil {
		if isUniqueViolation(err) {
			// The same request arrived twice at once: answer with the one that won.
			if order := s.byIdempotencyKey(ctx, customerID, idempotencyKey); order != nil {
				return order, nil
			}
			return nil, httpx.Conflict("não foi possível gerar o pedido, tente novamente")
		}
		return nil, httpx.Internal(err)
	}
	return s.Get(ctx, customerID, models.RoleCustomer, order.ID)
}

// priceItems checks the customer's cars and prices each one by its own rule:
// the wash for its vehicle type + its add-ons, each at the country's price.
func (s *OrderService) priceItems(ctx context.Context, customerID string, country models.Country, lines []dto.OrderItemRequest) ([]models.OrderItem, error) {
	if len(lines) == 0 {
		return nil, httpx.ValidationError("adicione pelo menos um carro")
	}
	if len(lines) > models.MaxOrderItems {
		return nil, httpx.ValidationError(fmt.Sprintf("no máximo %d carros por pedido", models.MaxOrderItems))
	}
	multipliers, err := s.catalog.Multipliers(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	items := make([]models.OrderItem, 0, len(lines))
	for i, line := range lines {
		if seen[line.VehicleID] {
			return nil, httpx.ValidationError("o mesmo carro foi adicionado duas vezes")
		}
		seen[line.VehicleID] = true
		var vehicle models.Vehicle
		if err := s.db.WithContext(ctx).First(&vehicle, "id = ? AND user_id = ?", line.VehicleID, customerID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, httpx.NotFound("veículo não encontrado")
			}
			return nil, httpx.Internal(err)
		}
		var service models.Service
		if err := s.db.WithContext(ctx).First(&service, "id = ? AND active = ?", line.ServiceID, true).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, httpx.NotFound("serviço não encontrado")
			}
			return nil, httpx.Internal(err)
		}
		if !models.FitsVehicle(service.ID, vehicle.Type) {
			return nil, httpx.ValidationError(fmt.Sprintf("%s não é feita em moto", service.Name))
		}
		multiplier, ok := multipliers[vehicle.Type]
		if !ok {
			return nil, httpx.ValidationError("tipo de veículo inválido")
		}
		var addOns []models.AddOn
		if len(line.AddOnIDs) > 0 {
			if err := s.db.WithContext(ctx).Where("id IN ? AND active = ?", line.AddOnIDs, true).Find(&addOns).Error; err != nil {
				return nil, httpx.Internal(err)
			}
			if len(addOns) != len(uniqueStrings(line.AddOnIDs)) {
				return nil, httpx.ValidationError("um ou mais adicionais são inválidos")
			}
			for _, addOn := range addOns {
				if !models.FitsVehicle(addOn.ID, vehicle.Type) {
					return nil, httpx.ValidationError(fmt.Sprintf("%s não é feita em moto", addOn.Name))
				}
			}
		}
		item := models.OrderItem{
			Position:    i,
			VehicleID:   vehicle.ID,
			ServiceID:   service.ID,
			VehicleType: vehicle.Type,
			PriceCents:  pricing.Wash(country, pricing.ForVehicle(service.BasePriceCents, multiplier)),
		}
		for _, addOn := range addOns {
			addOn.PriceCents = pricing.AddOn(country, addOn.PriceCents)
			item.PriceCents += addOn.PriceCents
			item.AddOns = append(item.AddOns, models.OrderAddOn{AddOnID: addOn.ID, Name: addOn.Name, PriceCents: addOn.PriceCents})
		}
		items = append(items, item)
	}
	return items, nil
}

// byIdempotencyKey finds the customer's order created with this key, if any.
func (s *OrderService) byIdempotencyKey(ctx context.Context, customerID, key string) *models.Order {
	if key == "" {
		return nil
	}
	var order models.Order
	if err := s.db.WithContext(ctx).Select("id").First(&order, "customer_id = ? AND idempotency_key = ?", customerID, key).Error; err != nil {
		return nil
	}
	out, err := s.Get(ctx, customerID, models.RoleCustomer, order.ID)
	if err != nil {
		return nil
	}
	return out
}

func (s *OrderService) ListForCustomer(ctx context.Context, customerID string, page, pageSize int, status string) ([]models.Order, int64, error) {
	query := s.db.WithContext(ctx).Model(&models.Order{}).Where("customer_id = ?", customerID)
	if status != "" {
		query = query.Where("status = ?", status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	var orders []models.Order
	if err := s.withDetails(query).Order("created_at desc").
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&orders).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	return orders, total, nil
}

func (s *OrderService) ListForProvider(ctx context.Context, providerID string, page, pageSize int, status string) ([]models.Order, int64, error) {
	query := s.db.WithContext(ctx).Model(&models.Order{}).Where("provider_id = ?", providerID)
	if status != "" {
		query = query.Where("status = ?", status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	var orders []models.Order
	if err := s.withDetails(query).Order("created_at desc").
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&orders).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	return orders, total, nil
}

// ListAvailable returns unassigned requests for providers.
func (s *OrderService) ListAvailable(ctx context.Context, providerID string, page, pageSize int) ([]models.Order, int64, error) {
	if err := RequirePixKey(ctx, s.db, providerID); err != nil {
		return nil, 0, err
	}
	// Only orders of the country where the Washer works.
	query := acceptable(s.db.WithContext(ctx).Model(&models.Order{}), time.Now()).
		Where("country = (?)", s.db.Model(&models.ProviderProfile{}).Select("country").Where("user_id = ?", providerID))
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	var orders []models.Order
	if err := s.withDetails(query).Order("scheduled_at asc").
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&orders).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	return orders, total, nil
}

func (s *OrderService) Get(ctx context.Context, userID string, role models.Role, orderID string) (*models.Order, error) {
	var order models.Order
	if err := s.withDetails(s.db.WithContext(ctx)).First(&order, "id = ?", orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if !canAccessOrder(order, userID, role) {
		return nil, httpx.Forbidden("você não tem acesso a este pedido")
	}
	return &order, nil
}

func (s *OrderService) Accept(ctx context.Context, providerID, orderID string) (*models.Order, error) {
	if err := RequirePixKey(ctx, s.db, providerID); err != nil {
		return nil, err
	}
	var order models.Order
	if err := s.db.WithContext(ctx).First(&order, "id = ?", orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if order.ProviderID != nil {
		if *order.ProviderID == providerID {
			return s.Get(ctx, providerID, models.RoleProvider, orderID)
		}
		return nil, httpx.Conflict("pedido já aceito por outro prestador")
	}
	if order.Status != models.OrderRequested {
		return nil, httpx.Conflict("pedido não está disponível para aceite")
	}
	if order.RespondBy != nil && !order.RespondBy.After(time.Now()) {
		return nil, httpx.Conflict("o prazo para aceitar este pedido terminou")
	}
	if order.Kind == models.OrderOnDemand && order.PaymentStatus != models.PaymentPaid {
		return nil, httpx.Conflict("pedido aguardando pagamento do cliente")
	}
	var profile models.ProviderProfile
	if err := s.db.WithContext(ctx).Where("user_id = ?", providerID).First(&profile).Error; err != nil {
		return nil, httpx.Forbidden("conclua seu cadastro de prestador primeiro")
	}
	if profile.Country != order.Country {
		return nil, httpx.Conflict("este pedido é de outro país")
	}
	if !profile.IsAvailable {
		return nil, httpx.Conflict("marque-se como disponível para aceitar pedidos")
	}

	now := time.Now()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Compare-and-set: the first Washer wins; a late accept loses to the deadline job.
		result := acceptable(tx.Model(&models.Order{}), now).Where("id = ?", orderID).
			Updates(map[string]interface{}{
				"provider_id": providerID,
				"status":      models.OrderAccepted,
				"accepted_at": now,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return httpx.Conflict("pedido já foi aceito")
		}
		return tx.Model(&models.Payment{}).Where("order_id = ?", orderID).
			Update("provider_id", providerID).Error
	})
	if err != nil {
		if appErr, ok := err.(*httpx.Error); ok {
			return nil, appErr
		}
		return nil, httpx.Internal(err)
	}
	return s.Get(ctx, providerID, models.RoleProvider, orderID)
}

func (s *OrderService) Advance(ctx context.Context, providerID, orderID string) (*models.Order, error) {
	var order models.Order
	if err := s.db.WithContext(ctx).First(&order, "id = ?", orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if err := ensureAssignedProvider(order, providerID); err != nil {
		return nil, err
	}
	next, ok := order.Status.Next(order.Kind)
	if !ok {
		if order.Status.IsActive() {
			return nil, httpx.Conflict("o pedido ainda não pode avançar")
		}
		return nil, httpx.Conflict("pedido já está no estado final")
	}
	if next == models.OrderCompleted {
		return nil, errCompletionCodeRequired
	}
	return s.applyStatus(ctx, &order, next)
}

func (s *OrderService) UpdateStatus(ctx context.Context, providerID, orderID string, target models.OrderStatus) (*models.Order, error) {
	if !target.Valid() {
		return nil, httpx.ValidationError("status inválido")
	}
	if target == models.OrderCancelled {
		return s.Cancel(ctx, providerID, models.RoleProvider, orderID, "")
	}
	var order models.Order
	if err := s.db.WithContext(ctx).First(&order, "id = ?", orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if err := ensureAssignedProvider(order, providerID); err != nil {
		return nil, err
	}
	// A detail order still being quoted or paid is out of the progression.
	current := orderStatusIndex(order.Kind, order.Status)
	if current < 0 || orderStatusIndex(order.Kind, target) <= current {
		return nil, httpx.Conflict("o status deve avançar na sequência do atendimento")
	}
	// Completing goes through CompletionService (customer code or support review).
	if target == models.OrderCompleted {
		return nil, errCompletionCodeRequired
	}
	return s.applyStatus(ctx, &order, target)
}

func (s *OrderService) applyStatus(ctx context.Context, order *models.Order, target models.OrderStatus) (*models.Order, error) {
	now := time.Now()
	updates := map[string]interface{}{"status": target}
	switch target {
	case models.OrderWashing, models.OrderAtShop:
		if order.StartedAt == nil {
			updates["started_at"] = now
		}
	case models.OrderCompleted:
		updates["completed_at"] = now
	case models.OrderCancelled:
		updates["cancelled_at"] = now
	}
	// Compare-and-set on the status we read: two Washer taps, or a completion
	// racing a cancellation, apply once; the loser gets 409.
	res := s.db.WithContext(ctx).Model(&models.Order{}).
		Where("id = ? AND status = ?", order.ID, order.Status).Updates(updates)
	if res.Error != nil {
		return nil, httpx.Internal(res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, errChanged
	}
	order.Status = target
	if target == models.OrderCompleted {
		if err := s.payment.SettleOrder(ctx, order); err != nil {
			slog.Error("failed to settle completed order", "order_id", order.ID, "error", err)
		}
		if order.ProviderID != nil {
			if err := CheckGoals(ctx, s.db, *order.ProviderID, now); err != nil {
				slog.Error("failed to check goals", "order_id", order.ID, "error", err)
			}
		}
	}
	return s.Get(ctx, order.CustomerID, models.RoleAdmin, order.ID)
}

func (s *OrderService) UpdateLocation(ctx context.Context, providerID, orderID string, lat, lng float64) (*models.Order, error) {
	var order models.Order
	if err := s.db.WithContext(ctx).First(&order, "id = ?", orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if err := ensureAssignedProvider(order, providerID); err != nil {
		return nil, err
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&order).Updates(map[string]interface{}{
			"provider_lat": lat,
			"provider_lng": lng,
		}).Error; err != nil {
			return err
		}
		return tx.Model(&models.ProviderProfile{}).Where("user_id = ?", providerID).
			Updates(map[string]interface{}{"lat": lat, "lng": lng}).Error
	})
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return s.Get(ctx, providerID, models.RoleProvider, orderID)
}

func (s *OrderService) Cancel(ctx context.Context, actorID string, role models.Role, orderID, reason string) (*models.Order, error) {
	var order models.Order
	if err := s.db.WithContext(ctx).First(&order, "id = ?", orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if !canAccessOrder(order, actorID, role) {
		return nil, httpx.Forbidden("você não tem acesso a este pedido")
	}
	if !order.Status.IsActive() {
		return nil, httpx.Conflict("pedido já está finalizado")
	}
	switch {
	case order.Kind == models.OrderDetail && role == models.RoleCustomer:
		if orderStatusIndex(order.Kind, order.Status) > 0 {
			return nil, httpx.Conflict("o carro já foi buscado e o pedido não pode mais ser cancelado; você pode pedir o carro de volta, sem reembolso")
		}
	case order.Kind == models.OrderDetail && role == models.RoleProvider:
		if orderStatusIndex(order.Kind, order.Status) > 0 {
			return nil, httpx.Conflict("o carro já foi buscado: conclua a devolução ao cliente")
		}
	case role == models.RoleCustomer && order.Status != models.OrderRequested && order.Status != models.OrderAccepted:
		return nil, httpx.Conflict("não é possível cancelar após o prestador iniciar o deslocamento")
	}

	now := time.Now()
	res := s.db.WithContext(ctx).Model(&models.Order{}).
		Where("id = ? AND status = ?", order.ID, order.Status).Updates(map[string]interface{}{
		"status":              models.OrderCancelled,
		"cancelled_at":        now,
		"cancellation_reason": reason,
	})
	if res.Error != nil {
		return nil, httpx.Internal(res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, errChanged
	}
	if err := s.payment.RefundOrder(ctx, order.ID); err != nil {
		slog.Error("failed to refund cancelled order", "order_id", order.ID, "error", err)
	}
	return s.Get(ctx, actorID, role, order.ID)
}

func (s *OrderService) AddReview(ctx context.Context, customerID, orderID string, req dto.ReviewRequest) (*models.Review, error) {
	var order models.Order
	if err := s.db.WithContext(ctx).First(&order, "id = ? AND customer_id = ?", orderID, customerID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if order.Status != models.OrderCompleted {
		return nil, httpx.Conflict("só é possível avaliar pedidos concluídos")
	}
	if order.ProviderID == nil {
		return nil, httpx.Conflict("pedido sem prestador")
	}

	var existing models.Review
	err := s.db.WithContext(ctx).Where("order_id = ?", orderID).First(&existing).Error
	if err == nil {
		return nil, httpx.Conflict("pedido já avaliado")
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, httpx.Internal(err)
	}

	review := models.Review{
		OrderID:    orderID,
		CustomerID: customerID,
		ProviderID: *order.ProviderID,
		Rating:     req.Rating,
		Tags:       req.Tags,
		Comment:    req.Comment,
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&review).Error; err != nil {
			return err
		}
		var profile models.ProviderProfile
		if err := tx.Where("user_id = ?", *order.ProviderID).First(&profile).Error; err != nil {
			return err
		}
		newCount := profile.RatingCount + 1
		newRating := (profile.Rating*float64(profile.RatingCount) + float64(req.Rating)) / float64(newCount)
		return tx.Model(&profile).Updates(map[string]interface{}{
			"rating":       math.Round(newRating*100) / 100,
			"rating_count": newCount,
		}).Error
	})
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return &review, nil
}

func (s *OrderService) GetReview(ctx context.Context, orderID string) (*models.Review, error) {
	var review models.Review
	if err := s.db.WithContext(ctx).Where("order_id = ?", orderID).First(&review).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("avaliação não encontrada")
		}
		return nil, httpx.Internal(err)
	}
	return &review, nil
}

func (s *OrderService) withDetails(db *gorm.DB) *gorm.DB {
	return db.
		Preload("Vehicle", func(d *gorm.DB) *gorm.DB { return d.Unscoped() }).
		Preload("Address", func(d *gorm.DB) *gorm.DB { return d.Unscoped() }).
		Preload("Service").
		Preload("AddOns").
		Preload("Items", func(d *gorm.DB) *gorm.DB { return d.Order("position") }).
		Preload("Items.Vehicle", func(d *gorm.DB) *gorm.DB { return d.Unscoped() }).
		Preload("Items.Service").
		Preload("Items.AddOns").
		Preload("Provider.Provider").
		Preload("Review").
		Preload("Payment").
		Preload("Photos", func(d *gorm.DB) *gorm.DB { return d.Order("created_at") }).
		Preload("Shop")
}

// acceptable narrows a query to orders a Washer may still accept at now:
// unassigned, inside the reply deadline and, if on demand, already paid.
func acceptable(db *gorm.DB, now time.Time) *gorm.DB {
	return db.Where("status = ? AND provider_id IS NULL", models.OrderRequested).
		Where("respond_by IS NULL OR respond_by > ?", now.UTC()).
		Where("kind = ? OR payment_status = ?", models.OrderScheduled, models.PaymentPaid)
}

func canAccessOrder(order models.Order, userID string, role models.Role) bool {
	switch role {
	case models.RoleAdmin:
		return true
	case models.RoleProvider:
		if order.ProviderID != nil && *order.ProviderID == userID {
			return true
		}
		// Providers can inspect still-unassigned requests before accepting.
		return order.ProviderID == nil && order.Status == models.OrderRequested
	default:
		return order.CustomerID == userID
	}
}

func ensureAssignedProvider(order models.Order, providerID string) error {
	if order.ProviderID == nil || *order.ProviderID != providerID {
		return httpx.Forbidden("pedido não está atribuído a você")
	}
	return nil
}

// orderStatusIndex is the position of status in the happy path of kind, or
// -1 when it is not on it.
func orderStatusIndex(kind models.OrderKind, status models.OrderStatus) int {
	for i, v := range models.Progression(kind) {
		if v == status {
			return i
		}
	}
	return -1
}

func newOrderCode() string {
	return "WH-" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:8])
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

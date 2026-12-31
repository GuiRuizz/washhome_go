package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/pricing"
	"gorm.io/gorm"
)

type CatalogService struct {
	db *gorm.DB
}

func NewCatalogService(db *gorm.DB) *CatalogService {
	return &CatalogService{db: db}
}

// activeCountry is the price rule of a country where washes are on sale.
func activeCountry(ctx context.Context, db *gorm.DB, code string) (models.Country, error) {
	var country models.Country
	err := db.WithContext(ctx).First(&country, "code = ? AND active = ?", strings.ToUpper(code), true).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return country, httpx.ValidationError("ainda não atendemos neste país")
	}
	if err != nil {
		return country, httpx.Internal(err)
	}
	return country, nil
}

// Countries lists where washes can be ordered, Brazil first.
func (s *CatalogService) Countries(ctx context.Context) ([]dto.Country, error) {
	out := []dto.Country{}
	if err := s.db.WithContext(ctx).Model(&models.Country{}).Where("active = ?", true).
		Order("CASE WHEN code = 'BR' THEN 0 ELSE 1 END, code").Find(&out).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return out, nil
}

// GetCatalog prices everything for a country. It reads the database every time,
// so a price an administrator saves is valid at once.
func (s *CatalogService) GetCatalog(ctx context.Context, countryCode string) (*dto.CatalogResponse, error) {
	country, err := activeCountry(ctx, s.db, countryCode)
	if err != nil {
		return nil, err
	}
	var services []models.Service
	if err := s.db.WithContext(ctx).Where("active = ?", true).Order("base_price_cents asc").Find(&services).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	var addOns []models.AddOn
	if err := s.db.WithContext(ctx).Where("active = ?", true).Order("price_cents asc").Find(&addOns).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	multipliers, err := s.Multipliers(ctx)
	if err != nil {
		return nil, err
	}

	out := &dto.CatalogResponse{
		Country:            country.Code,
		Currency:           country.Currency,
		Services:           make([]dto.Service, 0, len(services)),
		AddOns:             make([]dto.AddOn, 0, len(addOns)),
		VehicleMultipliers: multipliers,
	}
	for _, service := range services {
		item := dto.FromService(service)
		item.Prices = washPrices(country, service.BasePriceCents, multipliers)
		out.Services = append(out.Services, item)
	}
	for _, addOn := range addOns {
		item := dto.FromAddOn(addOn)
		item.PriceCents = pricing.AddOn(country, addOn.PriceCents)
		out.AddOns = append(out.AddOns, item)
	}
	return out, nil
}

func washPrices(country models.Country, baseCents int64, multipliers map[string]float64) map[string]int64 {
	out := make(map[string]int64, len(multipliers))
	for vehicleType, multiplier := range multipliers {
		out[vehicleType] = pricing.Wash(country, pricing.ForVehicle(baseCents, multiplier))
	}
	return out
}

func (s *CatalogService) Multipliers(ctx context.Context) (map[string]float64, error) {
	var rows []models.VehicleMultiplier
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	out := make(map[string]float64, len(rows))
	for _, row := range rows {
		out[row.Type] = row.Multiplier
	}
	// Safe defaults mirroring the Flutter app.
	defaults := map[string]float64{
		"hatch": 1.0, "sedan": 1.15, "suv": 1.3, "pickup": 1.4, "van": 1.5, "moto": 0.6,
	}
	for k, v := range defaults {
		if _, ok := out[k]; !ok {
			out[k] = v
		}
	}
	return out, nil
}

// GetTimeSlots returns hourly availability between 08:00 and 18:00. Sundays are
// closed and slots less than two hours in the future are unavailable.
func (s *CatalogService) GetTimeSlots(_ context.Context, date time.Time) ([]dto.TimeSlot, error) {
	now := time.Now()
	location := date.Location()
	closed := date.Weekday() == time.Sunday
	slots := make([]dto.TimeSlot, 0, 11)
	for hour := 8; hour <= 18; hour++ {
		start := time.Date(date.Year(), date.Month(), date.Day(), hour, 0, 0, 0, location)
		available := !closed && start.After(now.Add(2*time.Hour))
		slots = append(slots, dto.TimeSlot{Start: start, Available: available})
	}
	return slots, nil
}

func (s *CatalogService) ValidateCoupon(ctx context.Context, code string) (*dto.CouponResult, error) {
	normalized := strings.ToUpper(strings.TrimSpace(code))
	if normalized == "" {
		return nil, httpx.BadRequest("informe o código do cupom")
	}
	coupon, err := s.FindCoupon(ctx, normalized)
	if err != nil {
		return nil, err
	}
	if coupon == nil {
		return &dto.CouponResult{Valid: false, Message: "Cupom inválido"}, nil
	}
	return &dto.CouponResult{
		Valid:   true,
		Rate:    float64(coupon.Percent) / 100,
		Message: "Cupom aplicado!",
	}, nil
}

func (s *CatalogService) ListCoupons(ctx context.Context) ([]models.Coupon, error) {
	var coupons []models.Coupon
	if err := s.db.WithContext(ctx).Order("created_at desc").Find(&coupons).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return coupons, nil
}

func (s *CatalogService) CreateCoupon(ctx context.Context, in dto.CouponInput) (*models.Coupon, error) {
	code := strings.ToUpper(strings.TrimSpace(in.Code))
	if len(code) < 3 || strings.ContainsAny(code, " \t") {
		return nil, httpx.ValidationError("código deve ter ao menos 3 caracteres, sem espaços")
	}
	if in.Percent < 1 || in.Percent > 100 {
		return nil, httpx.ValidationError("desconto deve ser de 1% a 100%")
	}
	if in.ExpiresAt != nil && in.ExpiresAt.Before(time.Now()) {
		return nil, httpx.ValidationError("validade deve ser uma data futura")
	}
	coupon := models.Coupon{Code: code, Percent: in.Percent, MaxUses: in.MaxUses, ExpiresAt: in.ExpiresAt, Active: true}
	if err := s.db.WithContext(ctx).Create(&coupon).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, httpx.Conflict("já existe um cupom com este código")
		}
		return nil, httpx.Internal(err)
	}
	return &coupon, nil
}

func (s *CatalogService) SetCouponActive(ctx context.Context, id string, active bool) (*models.Coupon, error) {
	res := s.db.WithContext(ctx).Model(&models.Coupon{}).Where("id = ?", id).Update("active", active)
	if res.Error != nil {
		return nil, httpx.Internal(res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, httpx.NotFound("cupom não encontrado")
	}
	var coupon models.Coupon
	if err := s.db.WithContext(ctx).First(&coupon, "id = ?", id).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return &coupon, nil
}

// FindCoupon returns nil (without error) when the coupon does not exist or is
// no longer usable.
func (s *CatalogService) FindCoupon(ctx context.Context, code string) (*models.Coupon, error) {
	var coupon models.Coupon
	err := s.db.WithContext(ctx).Where("code = ?", strings.ToUpper(strings.TrimSpace(code))).First(&coupon).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, httpx.Internal(err)
	}
	now := time.Now()
	if !coupon.Active {
		return nil, nil
	}
	if coupon.ExpiresAt != nil && now.After(*coupon.ExpiresAt) {
		return nil, nil
	}
	if coupon.MaxUses > 0 && coupon.UsedCount >= coupon.MaxUses {
		return nil, nil
	}
	return &coupon, nil
}

package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/pricing"
	"golang.org/x/text/language"
	"gorm.io/gorm"
)

// largeChangePercent: a customer price that changes by more needs an extra
// confirmation.
const largeChangePercent = 30

// PricingService is the administrators' pricing page: base prices in BRL and
// the rule of each country.
type PricingService struct {
	db       *gorm.DB
	catalog  *CatalogService
	payments *PaymentService
}

func NewPricingService(db *gorm.DB, catalog *CatalogService, payments *PaymentService) *PricingService {
	return &PricingService{db: db, catalog: catalog, payments: payments}
}

// priceBook is everything that decides a price.
type priceBook struct {
	services    []models.Service
	addOns      []models.AddOn
	countries   []models.Country
	multipliers map[string]float64
}

func (s *PricingService) load(tx *gorm.DB) (*priceBook, error) {
	b := &priceBook{}
	// Detail is quoted by the shops, so it has no base price.
	if err := tx.Where("id <> ?", models.ServiceDetail).Order("base_price_cents, id").Find(&b.services).Error; err != nil {
		return nil, err
	}
	if err := tx.Order("price_cents, id").Find(&b.addOns).Error; err != nil {
		return nil, err
	}
	if err := tx.Order("CASE WHEN code = 'BR' THEN 0 ELSE 1 END, code").Find(&b.countries).Error; err != nil {
		return nil, err
	}
	var err error
	b.multipliers, err = (&CatalogService{db: tx}).Multipliers(tx.Statement.Context)
	return b, err
}

// lock lets one administrator at a time change prices: they all take Brazil's row.
func (s *PricingService) lock(tx *gorm.DB) (*priceBook, error) {
	if err := forUpdate(tx).First(&models.Country{}, "code = ?", models.BaseCountry).Error; err != nil {
		return nil, err
	}
	return s.load(tx)
}

func (b *priceBook) version() string {
	var parts []any
	for _, v := range b.services {
		parts = append(parts, v.ID, v.BasePriceCents)
	}
	for _, v := range b.addOns {
		parts = append(parts, v.ID, v.PriceCents)
	}
	for _, c := range b.countries {
		parts = append(parts, c.Code, c.Currency, c.Rate, c.Factor, c.MinPrice, c.RoundTo, c.Active)
	}
	raw, _ := json.Marshal(parts)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func (b *priceBook) prices() []dto.CountryPrices {
	out := make([]dto.CountryPrices, len(b.countries))
	for i, c := range b.countries {
		p := dto.CountryPrices{Country: c.Code, Currency: c.Currency, Services: map[string]map[string]int64{}, AddOns: map[string]int64{}}
		for _, v := range b.services {
			p.Services[v.ID] = washPrices(c, v.BasePriceCents, b.multipliers)
		}
		for _, v := range b.addOns {
			p.AddOns[v.ID] = pricing.AddOn(c, v.PriceCents)
		}
		out[i] = p
	}
	return out
}

// with returns a copy of the book with the changes of the page.
func (b *priceBook) with(in dto.PricingInput) (*priceBook, error) {
	next := &priceBook{services: slices.Clone(b.services), addOns: slices.Clone(b.addOns), countries: slices.Clone(b.countries), multipliers: b.multipliers}
	for _, item := range in.Services {
		i := slices.IndexFunc(next.services, func(v models.Service) bool { return v.ID == item.ID })
		if i < 0 {
			return nil, httpx.NotFound("serviço não encontrado")
		}
		next.services[i].BasePriceCents = item.BasePriceCents
	}
	for _, item := range in.AddOns {
		i := slices.IndexFunc(next.addOns, func(v models.AddOn) bool { return v.ID == item.ID })
		if i < 0 {
			return nil, httpx.NotFound("adicional não encontrado")
		}
		next.addOns[i].PriceCents = item.BasePriceCents
	}
	for _, input := range in.Countries {
		i := slices.IndexFunc(next.countries, func(c models.Country) bool { return strings.EqualFold(c.Code, input.Code) })
		if i < 0 {
			return nil, httpx.NotFound("país não encontrado")
		}
		// The currency of a country never changes: orders were made in it.
		input.Currency = next.countries[i].Currency
		rule, err := countryRule(input)
		if err != nil {
			return nil, err
		}
		c := &next.countries[i]
		c.Rate, c.Factor, c.MinPrice, c.RoundTo = rule.Rate, rule.Factor, rule.MinPrice, rule.RoundTo
	}
	return next, nil
}

// countryRule checks a country typed by an administrator.
func countryRule(in dto.PricingCountryInput) (models.Country, error) {
	c := models.Country{Code: strings.ToUpper(in.Code), Currency: strings.ToUpper(in.Currency), MinPrice: in.MinPrice, RoundTo: in.RoundTo}
	if region, err := language.ParseRegion(c.Code); err != nil || !region.IsCountry() || region.String() != c.Code {
		return c, httpx.ValidationError("código de país inválido")
	}
	if _, ok := pricing.Decimals(c.Currency); !ok {
		return c, httpx.ValidationError("moeda inválida; use o código ISO, como MXN")
	}
	var err error
	if c.Rate, err = pricing.ParseRate(in.Rate); err != nil || c.Rate > 1_000_000*pricing.Scale {
		return c, httpx.ValidationError("o câmbio deve ser maior que zero, com até 6 casas decimais")
	}
	if c.Factor, err = pricing.ParseRate(in.Factor); err != nil || c.Factor > 100*pricing.Scale {
		return c, httpx.ValidationError("o fator deve ser maior que zero e até 100, com até 6 casas decimais")
	}
	if c.RoundTo < 1 || c.RoundTo%pricing.ChargeUnit(c.Currency) != 0 {
		return c, httpx.ValidationError("o meio de pagamento não aceita este arredondamento para a moeda")
	}
	if c.Code == models.BaseCountry && (c.Currency != models.BaseCurrency || c.Rate != pricing.Scale || c.Factor != pricing.Scale) {
		return c, httpx.ValidationError("o Brasil é a base: câmbio e fator são sempre 1")
	}
	return c, nil
}

func isLargeChange(before, after int64) bool {
	diff := after - before
	if diff < 0 {
		diff = -diff
	}
	return diff*100 > before*largeChangePercent
}

// changes compares the customer prices of two books with the same countries.
func (b *priceBook) changes(next *priceBook) []dto.PricePreviewChange {
	out := []dto.PricePreviewChange{}
	before, after := b.prices(), next.prices()
	for i, country := range before {
		for _, v := range b.services {
			var worst *dto.PricePreviewChange
			for _, vehicleType := range vehicleTypes {
				old, now := country.Services[v.ID][vehicleType], after[i].Services[v.ID][vehicleType]
				// The larger share wins: |now-old|/old, compared without dividing.
				if old == now || (worst != nil && abs(now-old)*worst.Before <= abs(worst.After-worst.Before)*old) {
					continue
				}
				worst = &dto.PricePreviewChange{Country: country.Country, Currency: country.Currency, Kind: "service", ID: v.ID, Name: v.Name,
					VehicleType: vehicleType, Before: old, After: now, Large: isLargeChange(old, now)}
			}
			if worst != nil {
				out = append(out, *worst)
			}
		}
		for _, v := range b.addOns {
			if old, now := country.AddOns[v.ID], after[i].AddOns[v.ID]; old != now {
				out = append(out, dto.PricePreviewChange{Country: country.Country, Currency: country.Currency, Kind: "addOn", ID: v.ID, Name: v.Name,
					Before: old, After: now, Large: isLargeChange(old, now)})
			}
		}
	}
	return out
}

var vehicleTypes = []string{"hatch", "sedan", "suv", "pickup", "van", models.VehicleMoto}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

func (s *PricingService) Get(ctx context.Context) (*dto.Pricing, error) {
	b, err := s.load(s.db.WithContext(ctx))
	if err != nil {
		return nil, asHTTPError(err)
	}
	out := &dto.Pricing{Version: b.version(), Services: []dto.PricingItem{}, AddOns: []dto.PricingItem{}, Countries: []dto.PricingCountry{}, Prices: b.prices()}
	for _, v := range b.services {
		out.Services = append(out.Services, dto.PricingItem{ID: v.ID, Name: v.Name, BasePriceCents: v.BasePriceCents, Active: v.Active})
	}
	for _, v := range b.addOns {
		out.AddOns = append(out.AddOns, dto.PricingItem{ID: v.ID, Name: v.Name, BasePriceCents: v.PriceCents, Active: v.Active})
	}
	for _, c := range b.countries {
		places, _ := pricing.Decimals(c.Currency)
		out.Countries = append(out.Countries, dto.PricingCountry{Code: c.Code, Currency: c.Currency, Decimals: places,
			Rate: pricing.FormatRate(c.Rate), Factor: pricing.FormatRate(c.Factor), MinPrice: c.MinPrice, RoundTo: c.RoundTo,
			Active: c.Active, StripeAccepted: s.payments.AcceptsCurrency(c.Currency)})
	}
	return out, nil
}

// Preview prices the changes without saving them.
func (s *PricingService) Preview(ctx context.Context, in dto.PricingInput) (*dto.PricingPreview, error) {
	b, err := s.load(s.db.WithContext(ctx))
	if err != nil {
		return nil, asHTTPError(err)
	}
	next, err := b.with(in)
	if err != nil {
		return nil, err
	}
	return &dto.PricingPreview{Prices: next.prices(), Changes: b.changes(next)}, nil
}

// Save makes the changes valid for customers at once and records each one.
func (s *PricingService) Save(ctx context.Context, userID string, in dto.PricingInput) (*dto.Pricing, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		b, err := s.lock(tx)
		if err != nil {
			return err
		}
		if b.version() != in.Version {
			return httpx.NewError(http.StatusConflict, "pricing_changed", "os preços foram alterados por outra pessoa; atualize a página")
		}
		next, err := b.with(in)
		if err != nil {
			return err
		}
		if !in.ConfirmLargeChange && slices.ContainsFunc(b.changes(next), func(c dto.PricePreviewChange) bool { return c.Large }) {
			return httpx.NewError(http.StatusConflict, "large_change", "um preço muda mais de 30%; confirme a alteração")
		}
		var log []models.PriceChange
		record := func(kind, id, field, old, now string) bool {
			if old == now {
				return false
			}
			log = append(log, models.PriceChange{UserID: userID, Kind: kind, TargetID: id, Field: field, OldValue: old, NewValue: now})
			return true
		}
		number := func(n int64) string { return strconv.FormatInt(n, 10) }
		for i, v := range next.services {
			if record("service", v.ID, "basePrice", number(b.services[i].BasePriceCents), number(v.BasePriceCents)) {
				if err := tx.Model(&models.Service{}).Where("id = ?", v.ID).Update("base_price_cents", v.BasePriceCents).Error; err != nil {
					return err
				}
			}
		}
		for i, v := range next.addOns {
			if record("addOn", v.ID, "basePrice", number(b.addOns[i].PriceCents), number(v.PriceCents)) {
				if err := tx.Model(&models.AddOn{}).Where("id = ?", v.ID).Update("price_cents", v.PriceCents).Error; err != nil {
					return err
				}
			}
		}
		for i, c := range next.countries {
			old := b.countries[i]
			n := len(log)
			record("country", c.Code, "rate", pricing.FormatRate(old.Rate), pricing.FormatRate(c.Rate))
			record("country", c.Code, "factor", pricing.FormatRate(old.Factor), pricing.FormatRate(c.Factor))
			record("country", c.Code, "minPrice", number(old.MinPrice), number(c.MinPrice))
			record("country", c.Code, "roundTo", number(old.RoundTo), number(c.RoundTo))
			if len(log) == n {
				continue
			}
			if err := tx.Model(&models.Country{}).Where("code = ?", c.Code).Updates(map[string]any{
				"rate": c.Rate, "factor": c.Factor, "min_price": c.MinPrice, "round_to": c.RoundTo,
			}).Error; err != nil {
				return err
			}
		}
		if len(log) == 0 {
			return nil
		}
		return tx.Create(&log).Error
	})
	if err != nil {
		return nil, asHTTPError(err)
	}
	return s.Get(ctx)
}

// CreateCountry adds a country, inactive: the administrator checks its prices
// before customers see it.
func (s *PricingService) CreateCountry(ctx context.Context, userID string, in dto.PricingCountryInput) (*dto.Pricing, error) {
	c, err := countryRule(in)
	if err != nil {
		return nil, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&c).Error; err != nil {
			return err
		}
		return tx.Create(&models.PriceChange{UserID: userID, Kind: "country", TargetID: c.Code, Field: "created",
			NewValue: strings.Join([]string{c.Currency, pricing.FormatRate(c.Rate), pricing.FormatRate(c.Factor)}, " x ")}).Error
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, httpx.Conflict("este país já está cadastrado")
		}
		return nil, asHTTPError(err)
	}
	return s.Get(ctx)
}

func (s *PricingService) SetCountryActive(ctx context.Context, userID, code string, active bool) (*dto.Pricing, error) {
	code = strings.ToUpper(code)
	if code == models.BaseCountry && !active {
		return nil, httpx.ValidationError("o Brasil é a base e não pode ser desativado")
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.Country{}).Where("code = ? AND active <> ?", code, active).Update("active", active)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			err := tx.First(&models.Country{}, "code = ?", code).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return httpx.NotFound("país não encontrado")
			}
			return err // already so
		}
		return tx.Create(&models.PriceChange{UserID: userID, Kind: "country", TargetID: code, Field: "active",
			OldValue: strconv.FormatBool(!active), NewValue: strconv.FormatBool(active)}).Error
	})
	if err != nil {
		return nil, asHTTPError(err)
	}
	return s.Get(ctx)
}

// DeleteCountry removes a country nobody used; one with orders, addresses or
// Washers can only be switched off.
func (s *PricingService) DeleteCountry(ctx context.Context, userID, code string) (*dto.Pricing, error) {
	code = strings.ToUpper(code)
	if code == models.BaseCountry {
		return nil, httpx.ValidationError("o Brasil é a base e não pode ser excluído")
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var c models.Country
		if err := forUpdate(tx).First(&c, "code = ?", code).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return httpx.NotFound("país não encontrado")
			}
			return err
		}
		for _, model := range []any{&models.Order{}, &models.Address{}, &models.ProviderProfile{}} {
			var n int64
			if err := tx.Unscoped().Model(model).Where("country = ?", code).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				return httpx.Conflict("este país já foi usado; em vez de excluir, desative")
			}
		}
		if err := tx.Delete(&c).Error; err != nil {
			return err
		}
		return tx.Create(&models.PriceChange{UserID: userID, Kind: "country", TargetID: code, Field: "deleted",
			OldValue: strings.Join([]string{c.Currency, pricing.FormatRate(c.Rate), pricing.FormatRate(c.Factor)}, " x ")}).Error
	})
	if err != nil {
		return nil, asHTTPError(err)
	}
	return s.Get(ctx)
}

// History lists the latest changes, newest first.
func (s *PricingService) History(ctx context.Context, page, pageSize int) ([]dto.PriceChange, int64, error) {
	var total int64
	if err := s.db.WithContext(ctx).Model(&models.PriceChange{}).Count(&total).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	var rows []models.PriceChange
	if err := s.db.WithContext(ctx).Preload("User", func(d *gorm.DB) *gorm.DB { return d.Unscoped() }).
		Order("created_at DESC, id").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	out := make([]dto.PriceChange, len(rows))
	for i, r := range rows {
		out[i] = dto.PriceChange{ID: r.ID, Kind: r.Kind, TargetID: r.TargetID, Field: r.Field, OldValue: r.OldValue, NewValue: r.NewValue, CreatedAt: r.CreatedAt}
		if r.User != nil {
			out[i].UserName = r.User.Name
		}
	}
	return out, total, nil
}

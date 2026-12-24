package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
)

// DetailShopService registers Washers' detail shops (CNPJ looked up in the
// BrasilAPI, then approved by an admin) and lists them for customers.
type DetailShopService struct {
	db     *gorm.DB
	cfg    *config.Config
	client *http.Client
}

func NewDetailShopService(db *gorm.DB, cfg *config.Config) *DetailShopService {
	return &DetailShopService{db: db, cfg: cfg, client: &http.Client{Timeout: 10 * time.Second}}
}

// cnpjInfo is the part of the BrasilAPI CNPJ answer the shop needs.
type cnpjInfo struct {
	Situation  string `json:"descricao_situacao_cadastral"`
	LegalName  string `json:"razao_social"`
	TradeName  string `json:"nome_fantasia"`
	MainCNAE   int64  `json:"cnae_fiscal"`
	OtherCNAEs []struct {
		Code int64 `json:"codigo"`
	} `json:"cnaes_secundarios"`
}

// acceptedCNAE returns the first of the company's activities (main first)
// that is in accepted, or "".
func (i cnpjInfo) acceptedCNAE(accepted []string) string {
	codes := []int64{i.MainCNAE}
	for _, c := range i.OtherCNAEs {
		codes = append(codes, c.Code)
	}
	for _, c := range codes {
		if code := fmt.Sprintf("%07d", c); slices.Contains(accepted, code) {
			return code
		}
	}
	return ""
}

// NormalizeCNPJ keeps the digits of raw and checks the two check digits, so a
// typo is caught before asking the BrasilAPI.
func NormalizeCNPJ(raw string) (string, bool) {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, raw)
	if len(digits) != 14 || strings.Count(digits, digits[:1]) == 14 {
		return "", false
	}
	weights := []int{6, 5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2}
	check := func(n int) byte {
		sum := 0
		for i, w := range weights[13-n:] {
			sum += int(digits[i]-'0') * w
		}
		if d := sum % 11; d >= 2 {
			return byte('0' + 11 - d)
		}
		return '0'
	}
	return digits, digits[12] == check(12) && digits[13] == check(13)
}

// formatCNAE writes 4520005 as 4520-0/05.
func formatCNAE(code string) string {
	if len(code) != 7 {
		return code
	}
	return code[:4] + "-" + code[4:5] + "/" + code[5:]
}

func (s *DetailShopService) lookup(ctx context.Context, cnpj string) (*cnpjInfo, error) {
	unavailable := httpx.ServiceUnavailable("não foi possível consultar o CNPJ agora; tente de novo em alguns minutos")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.BrasilAPIURL+"/api/cnpj/v1/"+cnpj, nil)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	res, err := s.client.Do(req)
	if err != nil {
		slog.Warn("cnpj lookup failed", "error", err)
		return nil, unavailable
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusBadRequest:
		return nil, httpx.ValidationError("CNPJ não encontrado na Receita Federal")
	case res.StatusCode != http.StatusOK:
		slog.Warn("cnpj lookup failed", "status", res.StatusCode)
		return nil, unavailable
	}
	var info cnpjInfo
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&info); err != nil {
		slog.Warn("cnpj lookup: bad answer", "error", err)
		return nil, unavailable
	}
	return &info, nil
}

// Mine returns the Washer's shop.
func (s *DetailShopService) Mine(ctx context.Context, userID string) (*models.DetailShop, error) {
	var shop models.DetailShop
	if err := s.db.WithContext(ctx).First(&shop, "user_id = ?", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("você ainda não tem loja de detail")
		}
		return nil, httpx.Internal(err)
	}
	return &shop, nil
}

// Save opens the Washer's shop, or corrects it while it is not approved. The
// CNPJ must be active and have an accepted CNAE; the shop then waits for an
// admin.
func (s *DetailShopService) Save(ctx context.Context, userID string, req dto.DetailShopRequest) (*models.DetailShop, error) {
	cnpj, ok := NormalizeCNPJ(req.CNPJ)
	if !ok {
		return nil, httpx.ValidationError("CNPJ inválido")
	}
	settings, err := cleanShopSettings(req.ShopSettings)
	if err != nil {
		return nil, err
	}
	var shop models.DetailShop
	err = s.db.WithContext(ctx).First(&shop, "user_id = ?", userID).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, httpx.Internal(err)
	}
	if shop.Status == models.DetailShopApproved {
		return nil, httpx.Conflict("sua loja já está aprovada; fale com o suporte para alterar os dados")
	}
	var taken int64
	if err := s.db.WithContext(ctx).Model(&models.DetailShop{}).
		Where("cnpj = ? AND user_id <> ?", cnpj, userID).Count(&taken).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	if taken > 0 {
		return nil, httpx.Conflict("este CNPJ já tem uma loja cadastrada")
	}

	info, err := s.lookup(ctx, cnpj)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(strings.TrimSpace(info.Situation), "ATIVA") {
		return nil, httpx.ValidationError(fmt.Sprintf("o CNPJ não está ativo na Receita Federal (situação: %s)", info.Situation))
	}
	codes := s.cfg.DetailCNAEs
	if len(codes) == 0 {
		codes = []string{"4520005"} // washing, lubrication and polishing of vehicles
	}
	cnae := info.acceptedCNAE(codes)
	if cnae == "" {
		accepted := make([]string, len(codes))
		for i, c := range codes {
			accepted[i] = formatCNAE(c)
		}
		return nil, httpx.ValidationError("o CNPJ precisa ter o CNAE " + strings.Join(accepted, " ou ") + " (principal ou secundário)")
	}

	shop.UserID, shop.CNPJ, shop.CNAE = userID, cnpj, cnae
	shop.LegalName, shop.TradeName = info.LegalName, info.TradeName
	shop.BrandName = strings.TrimSpace(req.BrandName)
	shop.Street, shop.Number, shop.District = req.Street, req.Number, req.District
	shop.City, shop.State, shop.Zip = req.City, strings.ToUpper(req.State), req.Zip
	shop.Lat, shop.Lng = req.Lat, req.Lng
	shop.OpenDays, shop.OpensAt, shop.ClosesAt = settings.OpenDays, settings.OpensAt, settings.ClosesAt
	shop.Drivers, shop.Services = settings.Drivers, settings.Services
	shop.Status, shop.RejectReason, shop.ReviewedBy, shop.ReviewedAt = models.DetailShopPending, "", nil, nil
	shop.CheckedAt = time.Now()
	if err := s.db.WithContext(ctx).Save(&shop).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, httpx.Conflict("este CNPJ já tem uma loja cadastrada")
		}
		return nil, httpx.Internal(err)
	}
	return &shop, nil
}

// SaveSettings changes hours, drivers and options, in any status. Orders
// already made keep their pickup time and the options picked.
func (s *DetailShopService) SaveSettings(ctx context.Context, userID string, req dto.ShopSettings) (*models.DetailShop, error) {
	req, err := cleanShopSettings(req)
	if err != nil {
		return nil, err
	}
	var shop models.DetailShop
	if err := s.db.WithContext(ctx).First(&shop, "user_id = ?", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("você ainda não tem uma loja de detail")
		}
		return nil, httpx.Internal(err)
	}
	shop.OpenDays, shop.OpensAt, shop.ClosesAt = req.OpenDays, req.OpensAt, req.ClosesAt
	shop.Drivers, shop.Services = req.Drivers, req.Services
	if err := s.db.WithContext(ctx).Model(&shop).
		Select("open_days", "opens_at", "closes_at", "drivers", "services").Updates(&shop).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return &shop, nil
}

// DetailPickupGap is how long one pickup keeps a driver of the shop busy.
const DetailPickupGap = 2 * time.Hour

// cleanShopSettings checks the pickup days (1 to 6, no repeats) and times,
// and trims the options, refusing repeated ones.
func cleanShopSettings(req dto.ShopSettings) (dto.ShopSettings, error) {
	for i, d := range req.OpenDays {
		if d < '1' || d > '6' || strings.ContainsRune(req.OpenDays[:i], d) {
			return req, httpx.ValidationError("dias de atendimento inválidos")
		}
	}
	opens, err1 := time.Parse("15:04", req.OpensAt)
	closes, err2 := time.Parse("15:04", req.ClosesAt)
	if err1 != nil || err2 != nil || !opens.Before(closes) {
		return req, httpx.ValidationError("horário de atendimento inválido")
	}
	services := make([]string, 0, len(req.Services))
	for _, name := range req.Services {
		name = strings.TrimSpace(name)
		for _, other := range services {
			if strings.EqualFold(other, name) {
				return req, httpx.ValidationError("o serviço \"" + name + "\" está repetido")
			}
		}
		services = append(services, name)
	}
	req.Services = services
	return req, nil
}

// pickupsNear counts, per shop, the detail pickups within DetailPickupGap of
// at, from orders not yet picked up or dropped. A shop is busy when the count
// reaches its drivers.
func pickupsNear(ctx context.Context, db *gorm.DB, at time.Time) (map[string]int, error) {
	var ids []string
	err := db.WithContext(ctx).Model(&models.Order{}).
		Where("kind = ? AND shop_id IS NOT NULL AND status IN ?", models.OrderDetail,
			[]models.OrderStatus{models.OrderQuoteRequested, models.OrderQuoted, models.OrderAccepted, models.OrderPickingUp}).
		Where("scheduled_at > ? AND scheduled_at < ?", at.Add(-DetailPickupGap), at.Add(DetailPickupGap)).
		Pluck("shop_id", &ids).Error
	count := make(map[string]int, len(ids))
	for _, id := range ids {
		count[id]++
	}
	return count, err
}

// Available lists the approved shops whose Washer is online, that pick cars
// up at pickupAt (now when zero) and have no other pickup near it. Nearest
// first when both the shop and the customer's address have coordinates.
func (s *DetailShopService) Available(ctx context.Context, customerID, addressID string, pickupAt time.Time, timeZone string) ([]dto.DetailShopCard, error) {
	loc, err := customerLocation(timeZone)
	if err != nil {
		return nil, err
	}
	if pickupAt.IsZero() {
		pickupAt = time.Now()
	}
	var shops []models.DetailShop
	if err := s.db.WithContext(ctx).
		Joins("JOIN provider_profiles ON provider_profiles.user_id = detail_shops.user_id").
		Where("detail_shops.status = ? AND detail_shops.user_id <> ?", models.DetailShopApproved, customerID).
		Where("provider_profiles.is_available = ? AND provider_profiles.pix_key <> ''", true).
		Preload("User.Provider").Order("detail_shops.brand_name").Find(&shops).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	near, err := pickupsNear(ctx, s.db, pickupAt)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	var address models.Address
	if addressID != "" {
		if err := s.db.WithContext(ctx).First(&address, "id = ? AND user_id = ?", addressID, customerID).Error; err != nil {
			return nil, httpx.NotFound("endereço não encontrado")
		}
	}
	cards := []dto.DetailShopCard{}
	for _, shop := range shops {
		// A shop with no options yet (made before options existed) can't be ordered from.
		if near[shop.ID] >= shop.Drivers || len(shop.Services) == 0 || !shop.OpenAt(pickupAt.In(loc)) {
			continue
		}
		card := dto.FromDetailShopCard(shop)
		if (address.Lat != 0 || address.Lng != 0) && (shop.Lat != 0 || shop.Lng != 0) {
			km := math.Round(distanceKm(address.Lat, address.Lng, shop.Lat, shop.Lng)*10) / 10
			card.DistanceKm = &km
		}
		cards = append(cards, card)
	}
	// Shops without coordinates go last.
	sort.SliceStable(cards, func(a, b int) bool {
		da, db := cards[a].DistanceKm, cards[b].DistanceKm
		return da != nil && (db == nil || *da < *db)
	})
	return cards, nil
}

// distanceKm is the great-circle distance between two points.
func distanceKm(lat1, lng1, lat2, lng2 float64) float64 {
	rad := func(d float64) float64 { return d * math.Pi / 180 }
	dLat, dLng := rad(lat2-lat1), rad(lng2-lng1)
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(rad(lat1))*math.Cos(rad(lat2))*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 6371 * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// List returns every shop with this status ("" for all), for admins.
func (s *DetailShopService) List(ctx context.Context, status string) ([]models.DetailShop, error) {
	query := s.db.WithContext(ctx).Preload("User").Order("created_at desc")
	if status != "" {
		query = query.Where("status = ?", status)
	}
	var shops []models.DetailShop
	if err := query.Find(&shops).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return shops, nil
}

// Review approves or rejects (with a reason) a pending shop.
func (s *DetailShopService) Review(ctx context.Context, adminID, shopID string, approve bool, reason string) (*models.DetailShop, error) {
	reason = strings.TrimSpace(reason)
	if !approve && reason == "" {
		return nil, httpx.ValidationError("informe o motivo da recusa")
	}
	status := models.DetailShopApproved
	if !approve {
		status = models.DetailShopRejected
	} else {
		reason = ""
	}
	now := time.Now()
	res := s.db.WithContext(ctx).Model(&models.DetailShop{}).
		Where("id = ? AND status = ?", shopID, models.DetailShopPending).
		Updates(map[string]interface{}{"status": status, "reject_reason": reason, "reviewed_by": adminID, "reviewed_at": now})
	if res.Error != nil {
		return nil, httpx.Internal(res.Error)
	}
	var shop models.DetailShop
	if err := s.db.WithContext(ctx).Preload("User").First(&shop, "id = ?", shopID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("loja não encontrada")
		}
		return nil, httpx.Internal(err)
	}
	if res.RowsAffected == 0 {
		return nil, httpx.Conflict("esta loja não está aguardando análise")
	}
	return &shop, nil
}

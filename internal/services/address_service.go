package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
)

type AddressService struct {
	db     *gorm.DB
	client *http.Client
}

func NewAddressService(db *gorm.DB) *AddressService {
	return &AddressService{db: db, client: &http.Client{Timeout: 6 * time.Second}}
}

func (s *AddressService) List(ctx context.Context, userID string) ([]models.Address, error) {
	var addresses []models.Address
	if err := s.db.WithContext(ctx).Where("user_id = ?", userID).
		Order("created_at desc").Find(&addresses).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return addresses, nil
}

func (s *AddressService) Get(ctx context.Context, userID, id string) (*models.Address, error) {
	var address models.Address
	if err := s.db.WithContext(ctx).First(&address, "id = ? AND user_id = ?", id, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("endereço não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	return &address, nil
}

func (s *AddressService) Create(ctx context.Context, userID string, req dto.AddressRequest) (*models.Address, error) {
	address := toAddressModel(userID, req)
	if err := s.db.WithContext(ctx).Create(&address).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return &address, nil
}

func (s *AddressService) Update(ctx context.Context, userID, id string, req dto.AddressRequest) (*models.Address, error) {
	address, err := s.Get(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	updated := toAddressModel(userID, req)
	if err := s.db.WithContext(ctx).Model(address).Updates(map[string]interface{}{
		"label":               updated.Label,
		"kind":                updated.Kind,
		"street":              updated.Street,
		"number":              updated.Number,
		"complement":          updated.Complement,
		"district":            updated.District,
		"city":                updated.City,
		"state":               updated.State,
		"zip":                 updated.Zip,
		"lat":                 updated.Lat,
		"lng":                 updated.Lng,
		"notes":               updated.Notes,
		"has_water_and_power": updated.HasWaterAndPower,
	}).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return s.Get(ctx, userID, id)
}

func (s *AddressService) Delete(ctx context.Context, userID, id string) error {
	address, err := s.Get(ctx, userID, id)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Delete(address).Error
}

var nonDigits = regexp.MustCompile(`\D`)

// LookupCEP queries ViaCEP for address information.
func (s *AddressService) LookupCEP(ctx context.Context, rawCEP string) (*dto.CepInfo, error) {
	digits := nonDigits.ReplaceAllString(rawCEP, "")
	if len(digits) != 8 {
		return nil, httpx.BadRequest("CEP inválido")
	}
	endpoint := fmt.Sprintf("https://viacep.com.br/ws/%s/json/", url.PathEscape(digits))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	req.Header.Set("User-Agent", "WashHomeAPI/1.0")

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, httpx.Wrap(err, http.StatusBadGateway, "cep_unavailable", "não foi possível consultar o CEP")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, httpx.NewError(http.StatusBadGateway, "cep_unavailable", "não foi possível consultar o CEP")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, httpx.Internal(err)
	}
	var payload struct {
		CEP        string `json:"cep"`
		Street     string `json:"logradouro"`
		District   string `json:"bairro"`
		City       string `json:"localidade"`
		State      string `json:"uf"`
		Complement string `json:"complemento"`
		Error      bool   `json:"erro"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, httpx.NewError(http.StatusBadGateway, "cep_unavailable", "resposta inválida do serviço de CEP")
	}
	if payload.Error || payload.City == "" {
		return nil, httpx.NotFound("CEP não encontrado")
	}
	return &dto.CepInfo{
		Street:   payload.Street,
		District: payload.District,
		City:     payload.City,
		State:    strings.ToUpper(payload.State),
		Zip:      formatCEP(digits),
	}, nil
}

func toAddressModel(userID string, req dto.AddressRequest) models.Address {
	return models.Address{
		UserID:           userID,
		Label:            req.Label,
		Kind:             req.Kind,
		Street:           req.Street,
		Number:           req.Number,
		Complement:       req.Complement,
		District:         req.District,
		City:             req.City,
		State:            strings.ToUpper(req.State),
		Zip:              formatCEP(req.Zip),
		Lat:              req.Lat,
		Lng:              req.Lng,
		Notes:            req.Notes,
		HasWaterAndPower: req.HasWaterAndPower,
	}
}

func formatCEP(raw string) string {
	digits := nonDigits.ReplaceAllString(raw, "")
	if len(digits) != 8 {
		return raw
	}
	return digits[:5] + "-" + digits[5:]
}

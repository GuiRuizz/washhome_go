package services

import (
	"context"
	"errors"
	"strings"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/pricing"
	"gorm.io/gorm"
)

type ProviderService struct {
	db *gorm.DB
}

func NewProviderService(db *gorm.DB) *ProviderService {
	return &ProviderService{db: db}
}

// List returns public provider profiles, optionally only those available now.
func (s *ProviderService) List(ctx context.Context, availableOnly bool, page, pageSize int) ([]models.ProviderProfile, int64, error) {
	query := s.db.WithContext(ctx).Model(&models.ProviderProfile{})
	if availableOnly {
		query = query.Where("is_available = ?", true)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	var profiles []models.ProviderProfile
	if err := query.Preload("User").Order("rating desc, rating_count desc").
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&profiles).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	return profiles, total, nil
}

func (s *ProviderService) GetByUserID(ctx context.Context, userID string) (*models.ProviderProfile, error) {
	var profile models.ProviderProfile
	if err := s.db.WithContext(ctx).Preload("User").Where("user_id = ?", userID).First(&profile).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("prestador não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	return &profile, nil
}

func (s *ProviderService) UpdateMine(ctx context.Context, userID string, req dto.UpdateProviderRequest) (*models.ProviderProfile, error) {
	profile, err := s.GetByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	updates := map[string]interface{}{}
	if req.Country != nil && !strings.EqualFold(*req.Country, profile.Country) {
		country, err := activeCountry(ctx, s.db, *req.Country)
		if err != nil {
			return nil, err
		}
		var open int64
		if err := s.db.WithContext(ctx).Model(&models.Order{}).Where("provider_id = ? AND status NOT IN ?", userID,
			[]models.OrderStatus{models.OrderCompleted, models.OrderCancelled, models.OrderExpired}).Count(&open).Error; err != nil {
			return nil, httpx.Internal(err)
		}
		if open > 0 {
			return nil, httpx.Conflict("conclua seus pedidos em andamento antes de mudar de país")
		}
		updates["country"] = country.Code
		if country.Code == models.BaseCountry && profile.PixKey == "" {
			updates["is_available"] = false
		}
	}
	if req.Bio != nil {
		updates["bio"] = *req.Bio
	}
	if req.Tools != nil {
		updates["tools"] = *req.Tools
	}
	if req.Lat != nil {
		updates["lat"] = *req.Lat
	}
	if req.Lng != nil {
		updates["lng"] = *req.Lng
	}
	if req.IsAvailable != nil {
		if *req.IsAvailable {
			if err := RequirePixKey(ctx, s.db, userID); err != nil {
				return nil, err
			}
		}
		updates["is_available"] = *req.IsAvailable
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(updates) > 0 {
			if err := tx.Model(profile).Updates(updates).Error; err != nil {
				return err
			}
		}
		if req.PhotoURL != nil {
			if err := tx.Model(&models.User{}).Where("id = ?", userID).
				Update("photo_url", *req.PhotoURL).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return s.GetByUserID(ctx, userID)
}

func (s *ProviderService) SetAvailability(ctx context.Context, userID string, available bool) (*models.ProviderProfile, error) {
	if available {
		if err := RequirePixKey(ctx, s.db, userID); err != nil {
			return nil, err
		}
	}
	if err := s.db.WithContext(ctx).Model(&models.ProviderProfile{}).
		Where("user_id = ?", userID).Update("is_available", available).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return s.GetByUserID(ctx, userID)
}

// Earnings summarizes completed orders and payout status for a provider.
func (s *ProviderService) Earnings(ctx context.Context, providerID string) (*dto.EarningsSummary, error) {
	var orders []models.Order
	if err := s.db.WithContext(ctx).
		Preload("Payment").
		Where("provider_id = ? AND status = ?", providerID, models.OrderCompleted).
		Order("completed_at desc").Find(&orders).Error; err != nil {
		return nil, httpx.Internal(err)
	}

	var credited []string
	if err := s.db.WithContext(ctx).Model(&models.WalletEntry{}).
		Where("provider_id = ? AND kind = ?", providerID, models.EntryServiceCredit).Pluck("order_id", &credited).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	inWallet := map[string]bool{}
	for _, id := range credited {
		inWallet[id] = true
	}
	summary := &dto.EarningsSummary{
		Currency: "brl",
		Payments: make([]dto.EarningsItem, 0, len(orders)),
	}
	for _, order := range orders {
		if order.Payment == nil {
			continue
		}
		payment := order.Payment
		summary.CompletedOrders++
		if order.Currency != models.BaseCurrency {
			// Totals are in BRL; this one shows only in the list.
		} else if payment.PaidOutAt != nil || payment.Method == models.PaymentMethodCash || inWallet[order.ID] {
			summary.TotalEarned += dto.CentsToReais(payment.ProviderAmountCents)
		} else {
			summary.TotalPending += dto.CentsToReais(payment.ProviderAmountCents)
		}
		status := "pending"
		if payment.PaidOutAt != nil {
			status = "paid_out"
		} else if payment.Method == models.PaymentMethodCash {
			status = "cash_collected"
		} else if inWallet[order.ID] {
			status = "in_wallet"
		}
		summary.Payments = append(summary.Payments, dto.EarningsItem{
			OrderID:        order.ID,
			ProviderAmount: pricing.Major(payment.ProviderAmountCents, order.Currency),
			Currency:       order.Currency,
			Status:         status,
			CompletedAt:    order.CompletedAt,
			PaidOutAt:      payment.PaidOutAt,
		})
	}
	return summary, nil
}

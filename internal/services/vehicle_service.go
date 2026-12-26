package services

import (
	"context"
	"errors"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
)

type VehicleService struct {
	db *gorm.DB
}

func NewVehicleService(db *gorm.DB) *VehicleService {
	return &VehicleService{db: db}
}

func (s *VehicleService) List(ctx context.Context, userID string) ([]models.Vehicle, error) {
	var vehicles []models.Vehicle
	if err := s.db.WithContext(ctx).Where("user_id = ?", userID).
		Order("is_primary desc, created_at desc").Find(&vehicles).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return vehicles, nil
}

func (s *VehicleService) Get(ctx context.Context, userID, id string) (*models.Vehicle, error) {
	var vehicle models.Vehicle
	if err := s.db.WithContext(ctx).First(&vehicle, "id = ? AND user_id = ?", id, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("veículo não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	return &vehicle, nil
}

func (s *VehicleService) Create(ctx context.Context, userID string, req dto.VehicleRequest) (*models.Vehicle, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&models.Vehicle{}).Where("user_id = ?", userID).Count(&count).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	vehicle := models.Vehicle{
		UserID:    userID,
		Brand:     req.Brand,
		Model:     req.Model,
		Color:     req.Color,
		ColorHex:  req.ColorHex,
		Plate:     req.Plate,
		Type:      req.Type,
		IsPrimary: req.IsPrimary || count == 0,
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if vehicle.IsPrimary {
			if err := tx.Model(&models.Vehicle{}).Where("user_id = ?", userID).
				Update("is_primary", false).Error; err != nil {
				return err
			}
		}
		return tx.Create(&vehicle).Error
	})
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return &vehicle, nil
}

func (s *VehicleService) Update(ctx context.Context, userID, id string, req dto.VehicleRequest) (*models.Vehicle, error) {
	vehicle, err := s.Get(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if req.IsPrimary {
			if err := tx.Model(&models.Vehicle{}).Where("user_id = ?", userID).
				Update("is_primary", false).Error; err != nil {
				return err
			}
		}
		return tx.Model(vehicle).Updates(map[string]interface{}{
			"brand":      req.Brand,
			"model":      req.Model,
			"color":      req.Color,
			"color_hex":  req.ColorHex,
			"plate":      req.Plate,
			"type":       req.Type,
			"is_primary": req.IsPrimary || vehicle.IsPrimary,
		}).Error
	})
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return s.Get(ctx, userID, id)
}

func (s *VehicleService) Delete(ctx context.Context, userID, id string) error {
	vehicle, err := s.Get(ctx, userID, id)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(vehicle).Error; err != nil {
			return err
		}
		if !vehicle.IsPrimary {
			return nil
		}
		var remaining models.Vehicle
		err := tx.Where("user_id = ?", userID).Order("created_at asc").First(&remaining).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return tx.Model(&remaining).Update("is_primary", true).Error
	})
}

func (s *VehicleService) SetPrimary(ctx context.Context, userID, id string) error {
	vehicle, err := s.Get(ctx, userID, id)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Vehicle{}).Where("user_id = ?", userID).
			Update("is_primary", false).Error; err != nil {
			return err
		}
		return tx.Model(vehicle).Update("is_primary", true).Error
	})
}

package services

import (
	"context"
	"sync"
	"time"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
)

// featureCacheTTL bounds how long another API instance can serve a flag after
// an administrator changes it. This instance drops its cache on every change.
const featureCacheTTL = 30 * time.Second

// FeatureService reads and changes the feature flags. Flags are checked on
// many requests, so they are kept in memory for featureCacheTTL.
type FeatureService struct {
	db *gorm.DB

	mu       sync.Mutex
	cache    map[string]models.FeatureFlag
	loadedAt time.Time
}

func NewFeatureService(db *gorm.DB) *FeatureService {
	return &FeatureService{db: db}
}

func (s *FeatureService) flags(ctx context.Context) (map[string]models.FeatureFlag, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache != nil && time.Since(s.loadedAt) < featureCacheTTL {
		return s.cache, nil
	}
	var rows []models.FeatureFlag
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	cache := make(map[string]models.FeatureFlag, len(rows))
	for _, row := range rows {
		cache[row.Key] = row
	}
	s.cache, s.loadedAt = cache, time.Now()
	return cache, nil
}

// Enabled reports whether key is on for platform (see models.FeatureFlag.On).
// A key without a row counts as on.
func (s *FeatureService) Enabled(ctx context.Context, key string, platform models.Platform) (bool, error) {
	flags, err := s.flags(ctx)
	if err != nil {
		return false, err
	}
	flag, ok := flags[key]
	return !ok || flag.On(platform), nil
}

// ForPlatform returns every feature of the catalog with its state on platform.
func (s *FeatureService) ForPlatform(ctx context.Context, platform models.Platform) (map[string]bool, error) {
	flags, err := s.flags(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(models.FeatureCatalog))
	for _, def := range models.FeatureCatalog {
		flag, ok := flags[def.Key]
		out[def.Key] = !ok || flag.On(platform)
	}
	return out, nil
}

// List returns the catalog with the state of each feature, for the admin panel.
func (s *FeatureService) List(ctx context.Context) ([]dto.FeatureFlag, error) {
	var rows []models.FeatureFlag
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	byKey := make(map[string]models.FeatureFlag, len(rows))
	for _, row := range rows {
		byKey[row.Key] = row
	}
	out := make([]dto.FeatureFlag, 0, len(models.FeatureCatalog))
	for _, def := range models.FeatureCatalog {
		flag, ok := byKey[def.Key]
		if !ok {
			flag = models.FeatureFlag{Key: def.Key, Web: true, App: true}
		}
		out = append(out, featureDTO(def, flag))
	}
	return out, nil
}

// Update switches a feature on or off for the platforms in req.
func (s *FeatureService) Update(ctx context.Context, adminID, key string, req dto.UpdateFeatureFlagRequest) (*dto.FeatureFlag, error) {
	def, ok := featureDef(key)
	if !ok {
		return nil, httpx.NotFound("funcionalidade não encontrada")
	}
	if req.Web == nil && req.App == nil {
		return nil, httpx.ValidationError("informe web e/ou app")
	}

	var flag models.FeatureFlag
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Attrs(models.FeatureFlag{Web: true, App: true}).
			FirstOrCreate(&flag, models.FeatureFlag{Key: key}).Error; err != nil {
			return err
		}
		if req.Web != nil {
			flag.Web = *req.Web
		}
		if req.App != nil {
			flag.App = *req.App
		}
		flag.UpdatedBy = &adminID
		// Select keeps false values, which Updates would skip.
		return tx.Model(&flag).Select("web", "app", "updated_by", "updated_at").Updates(&flag).Error
	})
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	s.cache = nil
	s.mu.Unlock()

	out := featureDTO(def, flag)
	return &out, nil
}

func featureDef(key string) (models.FeatureDef, bool) {
	for _, def := range models.FeatureCatalog {
		if def.Key == key {
			return def, true
		}
	}
	return models.FeatureDef{}, false
}

func featureDTO(def models.FeatureDef, flag models.FeatureFlag) dto.FeatureFlag {
	return dto.FeatureFlag{
		Key:         def.Key,
		Name:        def.Name,
		Description: def.Description,
		Web:         flag.Web,
		App:         flag.App,
		UpdatedAt:   flag.UpdatedAt,
	}
}

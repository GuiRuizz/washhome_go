package database

import (
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ensureFeatureFlags creates the row of each feature in models.FeatureCatalog
// that is not in the database yet, switched on for every platform. Rows that
// exist keep the values an administrator chose.
func ensureFeatureFlags(db *gorm.DB) error {
	rows := make([]models.FeatureFlag, 0, len(models.FeatureCatalog))
	for _, def := range models.FeatureCatalog {
		rows = append(rows, models.FeatureFlag{Key: def.Key, Web: true, App: true})
	}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
}

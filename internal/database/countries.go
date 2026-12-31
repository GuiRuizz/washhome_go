package database

import (
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
)

// ensureCountries creates the price rules on the first start. Brazil is the
// base; the others start inactive, with provisional rates, for an administrator
// to check. After that the table belongs to the pricing page: a country deleted
// there does not come back.
func ensureCountries(db *gorm.DB) error {
	var n int64
	if err := db.Model(&models.Country{}).Count(&n).Error; err != nil || n > 0 {
		return err
	}
	return db.Create(&[]models.Country{
		{Code: models.BaseCountry, Currency: models.BaseCurrency, Rate: 1_000_000, Factor: 1_000_000, RoundTo: 1, Active: true},
		{Code: "US", Currency: "USD", Rate: 200_000, Factor: 2_000_000, RoundTo: 10},
		{Code: "PT", Currency: "EUR", Rate: 170_000, Factor: 1_500_000, RoundTo: 10},
		{Code: "JP", Currency: "JPY", Rate: 30_000_000, Factor: 1_300_000, RoundTo: 100},
		{Code: "KR", Currency: "KRW", Rate: 280_000_000, Factor: 1_400_000, RoundTo: 1000},
	}).Error
}

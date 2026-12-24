package database

import (
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
)

// backfill brings rows created before a feature in line with it. Each step is
// idempotent and runs on every startup.
func backfill(db *gorm.DB) error {
	// Orders made before multi-car orders get their single car as an item.
	var orders []models.Order
	if err := db.Where("NOT EXISTS (SELECT 1 FROM order_items WHERE order_items.order_id = orders.id)").
		Find(&orders).Error; err != nil {
		return err
	}
	for _, o := range orders {
		err := db.Transaction(func(tx *gorm.DB) error {
			var vehicle models.Vehicle
			if err := tx.Unscoped().Select("type").First(&vehicle, "id = ?", o.VehicleID).Error; err != nil {
				vehicle.Type = "hatch"
			}
			item := models.OrderItem{OrderID: o.ID, VehicleID: o.VehicleID, ServiceID: o.ServiceID, VehicleType: vehicle.Type, PriceCents: o.PriceCents}
			if err := tx.Create(&item).Error; err != nil {
				return err
			}
			return tx.Model(&models.OrderAddOn{}).Where("order_id = ? AND order_item_id IS NULL", o.ID).
				Update("order_item_id", item.ID).Error
		})
		if err != nil {
			return err
		}
	}

	// Detail is no longer sold at a fixed price: shops quote it.
	if err := db.Model(&models.Service{}).Where("id = ? AND active = ?", models.ServiceDetail, true).
		Update("active", false).Error; err != nil {
		return err
	}

	// Providers without a Pix key can't take work until they add one.
	return db.Model(&models.ProviderProfile{}).
		Where("is_available = ? AND (pix_key IS NULL OR pix_key = '')", true).
		Update("is_available", false).Error
}

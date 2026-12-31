package database

import (
	"fmt"
	"log"
	"log/slog"
	"os"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/models"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Open connects to the configured database, runs migrations and seeds the
// catalog on first run.
func Open(cfg *config.Config) (*gorm.DB, error) {
	var dialector gorm.Dialector
	switch cfg.DBDriver {
	case "sqlite":
		dialector = sqlite.Open(cfg.DatabaseURL)
	case "postgres":
		dialector = postgres.Open(cfg.DatabaseURL)
	default:
		return nil, fmt.Errorf("unsupported DB_DRIVER %q (use sqlite or postgres)", cfg.DBDriver)
	}

	logMode := logger.Warn
	if cfg.LogLevel == "debug" {
		logMode = logger.Info
	}

	// Record-not-found is expected during seeding lookups, so keep it out of the
	// logs. Slow queries are still reported.
	gormLogger := logger.New(
		log.New(os.Stdout, "", log.LstdFlags),
		logger.Config{
			SlowThreshold:             200 * time.Millisecond,
			LogLevel:                  logMode,
			IgnoreRecordNotFoundError: true,
			Colorful:                  true,
		},
	)

	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: gormLogger,
		NowFunc: func() time.Time {
			return time.Now().UTC()
		},
	})
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get sql db: %w", err)
	}
	if cfg.DBDriver == "sqlite" {
		sqlDB.SetMaxOpenConns(1)
	} else {
		sqlDB.SetMaxOpenConns(20)
		sqlDB.SetMaxIdleConns(10)
		sqlDB.SetConnMaxLifetime(time.Hour)
	}

	if err := migrate(db); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := ensureFeatureFlags(db); err != nil {
		return nil, fmt.Errorf("feature flags: %w", err)
	}
	if err := ensureCountries(db); err != nil {
		return nil, fmt.Errorf("countries: %w", err)
	}

	if cfg.SeedDatabase {
		if err := Seed(db, cfg.SeedDemo, cfg.DemoPassword); err != nil {
			return nil, fmt.Errorf("seed: %w", err)
		}
	}
	if cfg.AdminEmail != "" {
		if err := ensureAdmin(db, cfg.AdminEmail, cfg.AdminPassword); err != nil {
			return nil, fmt.Errorf("create admin: %w", err)
		}
	}
	if err := backfill(db); err != nil {
		return nil, fmt.Errorf("backfill: %w", err)
	}

	slog.Info("database ready", "driver", cfg.DBDriver)
	return db, nil
}

func migrate(db *gorm.DB) error {
	return db.AutoMigrate(
		&models.User{},
		&models.ProviderProfile{},
		&models.Vehicle{},
		&models.Address{},
		&models.Service{},
		&models.AddOn{},
		&models.Coupon{},
		&models.VehicleMultiplier{},
		&models.Country{},
		&models.PriceChange{},
		&models.Order{},
		&models.OrderItem{},
		&models.OrderAddOn{},
		&models.Review{},
		&models.Payment{},
		&models.CompletionDispute{},
		&models.ServicePhoto{},
		&models.PixKeyChange{},
		&models.WalletEntry{},
		&models.WalletPayout{},
		&models.Goal{},
		&models.GoalLevel{},
		&models.GoalAchievement{},
		&models.Seller{},
		&models.SellerMember{},
		&models.ProductCategory{},
		&models.Product{},
		&models.ProductChange{},
		&models.CartItem{},
		&models.StoreOrder{},
		&models.SellerOrder{},
		&models.StoreOrderItem{},
		&models.StripeWebhookEvent{},
		&models.RefreshToken{},
		&models.PasswordResetToken{},
		&models.FeatureFlag{},
		&models.DetailShop{},
	)
}

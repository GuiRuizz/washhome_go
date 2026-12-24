package database

import (
	"path/filepath"
	"testing"

	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/security"
	"gorm.io/gorm"
)

func open(t *testing.T, cfg config.Config) *gorm.DB {
	t.Helper()
	cfg.DBDriver, cfg.LogLevel, cfg.SeedDatabase = "sqlite", "error", true
	db, err := Open(&cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func count(t *testing.T, db *gorm.DB, model any) int64 {
	t.Helper()
	var n int64
	if err := db.Model(model).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSeedWithoutDemo(t *testing.T) {
	db := open(t, config.Config{DatabaseURL: filepath.Join(t.TempDir(), "test.db")})

	if n := count(t, db, &models.User{}); n != 0 {
		t.Errorf("users = %d, want 0", n)
	}
	if n := count(t, db, &models.Product{}); n != 0 {
		t.Errorf("products = %d, want 0", n)
	}
	if n := count(t, db, &models.Seller{}); n != 1 {
		t.Errorf("sellers = %d, want only Wash Home", n)
	}
	if n := count(t, db, &models.Service{}); n != 5 { // 4 in the catalog plus the detail entry
		t.Errorf("services = %d, want 5", n)
	}
	if count(t, db, &models.ProductCategory{}) == 0 {
		t.Error("store categories were not seeded")
	}
}

func TestAdminIsCreatedOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	cfg := config.Config{DatabaseURL: path, AdminEmail: "owner@example.com", AdminPassword: "first-password"}
	open(t, cfg)
	cfg.AdminPassword = "second-password"
	db := open(t, cfg)

	var users []models.User
	if err := db.Find(&users).Error; err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Role != models.RoleAdmin || !security.CheckPassword(users[0].PasswordHash, "first-password") {
		t.Fatalf("want one admin with the first password, got %d users", len(users))
	}
}

func TestAdminEmailNeverPromotesAnAccount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	db := open(t, config.Config{DatabaseURL: path})
	if err := db.Create(&models.User{Name: "Someone", Email: "owner@example.com", Role: models.RoleCustomer}).Error; err != nil {
		t.Fatal(err)
	}
	db = open(t, config.Config{DatabaseURL: path, AdminEmail: "owner@example.com", AdminPassword: "long-enough-password"})

	var user models.User
	if err := db.First(&user, "email = ?", "owner@example.com").Error; err != nil {
		t.Fatal(err)
	}
	if user.Role != models.RoleCustomer {
		t.Fatalf("role = %s, want customer", user.Role)
	}
}

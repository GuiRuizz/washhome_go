package database

import (
	"errors"
	"log/slog"
	"time"

	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/security"
	"gorm.io/gorm"
)

// Seed inserts the reference catalog and, with demo, the demo accounts and
// sample products. It is idempotent and safe to run on every startup.
func Seed(db *gorm.DB, demo bool, demoPassword string) error {
	services := []models.Service{
		{ID: "srv-simples", Name: "Lavagem Simples", Description: "Lavagem externa, rodas e secagem", DurationMin: 40, BasePriceCents: 4000, Icon: "sparkle", Active: true},
		{ID: "srv-completa", Name: "Lavagem Completa", Description: "Externa + aspiração e limpeza interna", DurationMin: 70, BasePriceCents: 7000, Icon: "sparkle", Active: true},
		{ID: "srv-premium", Name: "Lavagem Premium", Description: "Completa + cera líquida e hidratação de plásticos", DurationMin: 100, BasePriceCents: 11000, Icon: "sparkle", Active: true},
		// Takes the catalog spot detail had: no water or hose needed at the address.
		{ID: "srv-seco", Name: "Lavagem a Seco", Description: "Limpeza externa sem água com produto próprio e microfibra", DurationMin: 45, BasePriceCents: 5000, Icon: "sparkle", Active: true},
		// Detail is quoted by a shop (see models.ServiceDetail), not sold here.
		{ID: models.ServiceDetail, Name: "Detalhamento", Description: "Polimento, vitrificação e higienização na loja de detail", DurationMin: 180, BasePriceCents: 0, Icon: "sparkle", Active: false},
	}
	for i := range services {
		s := services[i]
		if err := db.FirstOrCreate(&s, "id = ?", s.ID).Error; err != nil {
			return err
		}
	}

	addOns := []models.AddOn{
		{ID: "add-motor", Name: "Limpeza de motor", PriceCents: 4000, Icon: "wrench", Active: true},
		{ID: "add-ar", Name: "Higienização de ar-condicionado", PriceCents: 5000, Icon: "wind", Active: true},
		{ID: "add-vidros", Name: "Cristalização de vidros", PriceCents: 6000, Icon: "drop", Active: true},
		{ID: "add-bancos", Name: "Impermeabilização de bancos", PriceCents: 9000, Icon: "shieldCheck", Active: true},
	}
	for i := range addOns {
		a := addOns[i]
		if err := db.FirstOrCreate(&a, "id = ?", a.ID).Error; err != nil {
			return err
		}
	}

	multipliers := []models.VehicleMultiplier{
		{Type: "hatch", Multiplier: 1.0},
		{Type: "sedan", Multiplier: 1.15},
		{Type: "suv", Multiplier: 1.3},
		{Type: "pickup", Multiplier: 1.4},
		{Type: "van", Multiplier: 1.5},
		{Type: models.VehicleMoto, Multiplier: 0.6},
	}
	for i := range multipliers {
		m := multipliers[i]
		if err := db.FirstOrCreate(&m, "type = ?", m.Type).Error; err != nil {
			return err
		}
	}

	coupon := models.Coupon{Code: "BEMVINDO10", Percent: 10, Active: true}
	if err := db.FirstOrCreate(&coupon, "code = ?", coupon.Code).Error; err != nil {
		return err
	}

	if err := seedGoals(db); err != nil {
		return err
	}

	if err := seedStore(db); err != nil {
		return err
	}
	if demo {
		if err := seedDemoAccounts(db, demoPassword); err != nil {
			return err
		}
		if err := seedDemoStore(db, demoPassword); err != nil {
			return err
		}
	}

	slog.Info("catalog seeded", "demo", demo)
	return nil
}

// ensureAdmin creates the first admin. An existing account is left as it is:
// promoting it would hand admin access to whoever registered the e-mail first.
func ensureAdmin(db *gorm.DB, email, password string) error {
	var user models.User
	err := db.Where("email = ?", email).First(&user).Error
	if err == nil {
		if user.Role != models.RoleAdmin {
			slog.Warn("ADMIN_EMAIL belongs to a non-admin account; admin not created", "user_id", user.ID)
		}
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	hash, err := security.HashPassword(password)
	if err != nil {
		return err
	}
	user = models.User{
		Name: "Admin Wash Home", Email: email, PasswordHash: hash,
		Role: models.RoleAdmin, EmailVerified: true, Status: models.UserStatusActive,
	}
	if err := db.Create(&user).Error; err != nil {
		return err
	}
	slog.Info("admin account created", "user_id", user.ID)
	return nil
}

func seedDemoAccounts(db *gorm.DB, password string) error {
	customer, err := findOrCreateDemoUser(db, models.RoleCustomer, "Marina Almeida", "demo@washhome.com", "(11) 98888-7777", password)
	if err != nil {
		return err
	}
	providerUser, err := findOrCreateDemoUser(db, models.RoleProvider, "Rafael Costa", "provider@washhome.com", "(11) 97777-6655", password)
	if err != nil {
		return err
	}
	if _, err := findOrCreateDemoUser(db, models.RoleAdmin, "Admin Wash Home", "admin@washhome.com", "(11) 90000-0000", password); err != nil {
		return err
	}

	profile := models.ProviderProfile{
		UserID:      providerUser.ID,
		Bio:         "Lavador profissional com 8 anos de experiência.",
		Tools:       "Furgão equipado · produtos premium",
		Rating:      4.9,
		RatingCount: 42,
		Lat:         -23.5960,
		Lng:         -46.6410,
		IsAvailable: true,
		IsVerified:  true,
	}
	if err := db.FirstOrCreate(&profile, "user_id = ?", providerUser.ID).Error; err != nil {
		return err
	}
	// The demo Washer needs a Pix key to work (fill it once, keep later changes).
	if err := db.Model(&models.ProviderProfile{}).
		Where("user_id = ? AND (pix_key IS NULL OR pix_key = '')", providerUser.ID).
		Updates(map[string]interface{}{"pix_key_type": models.PixKeyEmail, "pix_key": "provider@washhome.com", "is_available": true}).Error; err != nil {
		return err
	}

	// Two approved demo detail shops with different hours, so the booking shows
	// the list change with the pickup time: on weekdays Costa Detail, on
	// Saturday mornings Brilho Express, and on Saturday afternoons none.
	// The CNPJs have valid check digits but are not real companies.
	now := time.Now()
	costa := models.DetailShop{
		UserID: providerUser.ID, CNPJ: "11222333000181", BrandName: "Costa Detail",
		LegalName: "Rafael Costa Estética Automotiva LTDA", CNAE: "4520005",
		Street: "Rua Domingos de Morais", Number: "1200", District: "Vila Mariana",
		City: "São Paulo", State: "SP", Zip: "04010-100", Lat: -23.5925, Lng: -46.6370,
		Status: models.DetailShopApproved, CheckedAt: now, ReviewedAt: &now,
		OpenDays: "12345", OpensAt: "08:00", ClosesAt: "18:00", Drivers: 1,
		Services: []string{"Polimento técnico", "Vitrificação de pintura", "Higienização interna", "Lavagem de motor"},
	}
	if err := seedDemoShop(db, costa); err != nil {
		return err
	}
	brilhoUser, err := findOrCreateDemoUser(db, models.RoleProvider, "Bruna Lima", "provider2@washhome.com", "(11) 96666-5544", password)
	if err != nil {
		return err
	}
	brilhoProfile := models.ProviderProfile{
		UserID: brilhoUser.ID, Bio: "Estética automotiva desde 2015.", Tools: "Loja própria · 2 motoristas",
		Lat: -23.5670, Lng: -46.6910, IsAvailable: true, IsVerified: true,
		PixKeyType: models.PixKeyEmail, PixKey: "provider2@washhome.com",
	}
	if err := db.FirstOrCreate(&brilhoProfile, "user_id = ?", brilhoUser.ID).Error; err != nil {
		return err
	}
	brilho := models.DetailShop{
		UserID: brilhoUser.ID, CNPJ: "77888999000181", BrandName: "Brilho Express",
		LegalName: "Bruna Lima Estética Automotiva LTDA", CNAE: "4520005",
		Street: "Rua dos Pinheiros", Number: "800", District: "Pinheiros",
		City: "São Paulo", State: "SP", Zip: "05422-001", Lat: -23.5660, Lng: -46.6890,
		Status: models.DetailShopApproved, CheckedAt: now, ReviewedAt: &now,
		OpenDays: "6", OpensAt: "08:00", ClosesAt: "12:00", Drivers: 2,
		Services: []string{"Polimento comercial", "Higienização de bancos", "Cristalização de vidros"},
	}
	if err := seedDemoShop(db, brilho); err != nil {
		return err
	}

	vehicle := models.Vehicle{
		UserID: customer.ID, Brand: "Honda", Model: "Civic", Color: "Prata",
		Plate: "ABC-1234", Type: "sedan", IsPrimary: true,
	}
	if err := db.FirstOrCreate(&vehicle, "user_id = ? AND plate = ?", customer.ID, vehicle.Plate).Error; err != nil {
		return err
	}

	address := models.Address{
		UserID: customer.ID, Label: "Casa", Kind: "home", Street: "Rua das Acácias",
		Number: "142", Complement: "Apto 32", District: "Vila Mariana", City: "São Paulo",
		State: "SP", Zip: "04020-000", Lat: -23.5896, Lng: -46.6357,
		Notes: "Portão azul, ligar ao chegar", HasWaterAndPower: true,
	}
	if err := db.FirstOrCreate(&address, "user_id = ? AND zip = ? AND number = ?", customer.ID, address.Zip, address.Number).Error; err != nil {
		return err
	}

	return nil
}

func findOrCreateDemoUser(db *gorm.DB, role models.Role, name, email, phone, password string) (*models.User, error) {
	var user models.User
	err := db.Where("email = ?", email).First(&user).Error
	if err == nil {
		return &user, nil
	}
	if err != gorm.ErrRecordNotFound {
		return nil, err
	}

	hash, err := security.HashPassword(password)
	if err != nil {
		return nil, err
	}
	user = models.User{
		Name: name, Email: email, Phone: phone, PasswordHash: hash,
		Role: role, EmailVerified: true, Status: models.UserStatusActive,
	}
	if err := db.Create(&user).Error; err != nil {
		return nil, err
	}
	slog.Info("demo account created", "email", email, "role", role)
	return &user, nil
}

// seedDemoShop creates a demo shop once. A shop seeded before shops had
// options gets this one's options and hours; later changes are kept.
func seedDemoShop(db *gorm.DB, shop models.DetailShop) error {
	want := shop
	if err := db.FirstOrCreate(&shop, "user_id = ?", shop.UserID).Error; err != nil {
		return err
	}
	if len(shop.Services) > 0 {
		return nil
	}
	return db.Model(&shop).Select("services", "open_days", "opens_at", "closes_at", "drivers").Updates(&want).Error
}

// seedGoals creates the starting Washer goals once; after that the admin owns them.
func seedGoals(db *gorm.DB) error {
	var n int64
	if err := db.Model(&models.Goal{}).Count(&n).Error; err != nil || n > 0 {
		return err
	}
	lv := func(target, bonusCents int64, level int) models.GoalLevel {
		return models.GoalLevel{Level: level, Target: target, BonusCents: bonusCents}
	}
	goals := []models.Goal{
		{Title: "Lavagens da semana", Metric: models.GoalWashes, Period: models.GoalWeekly, Active: true,
			Levels: []models.GoalLevel{lv(20, 3000, 1), lv(50, 10000, 2), lv(100, 25000, 3)}},
		{Title: "Lavagens do mês", Metric: models.GoalWashes, Period: models.GoalMonthly, Active: true,
			Levels: []models.GoalLevel{lv(80, 10000, 1), lv(200, 30000, 2), lv(400, 70000, 3)}},
		{Title: "Ganhos do mês", Metric: models.GoalEarnings, Period: models.GoalMonthly, Active: true,
			Levels: []models.GoalLevel{lv(200000, 5000, 1), lv(500000, 15000, 2), lv(1000000, 40000, 3)}},
	}
	return db.Create(&goals).Error
}

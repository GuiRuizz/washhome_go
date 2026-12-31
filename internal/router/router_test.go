package router_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/database"
	"github.com/washhome/api/internal/router"
	"github.com/washhome/api/internal/storage"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// newTestServer boots the full API against a throwaway SQLite database with the
// catalog and demo accounts seeded.
func newTestServer(t *testing.T) (http.Handler, *config.Config) {
	t.Helper()
	h, cfg, _ := newTestEnv(t)
	return h, cfg
}

// newTestEnv also returns the database, for tests that need to set up state
// the API can't reach on its own (a Stripe payment without Stripe).
func newTestEnv(t *testing.T) (http.Handler, *config.Config, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	cfg := &config.Config{
		Env:                "test",
		Port:               "0",
		DatabaseURL:        filepath.Join(t.TempDir(), "washhome-test.db"),
		DBDriver:           "sqlite",
		JWTSecret:          "test-secret-test-secret-test-secret",
		AccessTokenTTL:     time.Hour,
		RefreshTokenTTL:    24 * time.Hour,
		ResetTokenTTL:      time.Hour,
		StripeCurrency:     "brl",
		PlatformFeePercent: 15,
		FrontendURL:        "http://localhost:3000",
		CORSOrigins:        []string{"*"},
		LogLevel:           "error",
		SeedDatabase:       true,
		SeedDemo:           true,
		DemoPassword:       "123456",
		UploadDir:          t.TempDir(),
	}

	// TEST_POSTGRES_URL runs the test on Postgres (row locks only exist there).
	// It wipes that database's public schema: point it at a throwaway database.
	if url := os.Getenv("TEST_POSTGRES_URL"); url != "" {
		cfg.DBDriver, cfg.DatabaseURL = "postgres", url
		wipe, err := gorm.Open(postgres.Open(url), &gorm.Config{})
		if err != nil {
			t.Fatalf("open postgres: %v", err)
		}
		if err := wipe.Exec("DROP SCHEMA public CASCADE; CREATE SCHEMA public").Error; err != nil {
			t.Fatalf("reset postgres schema: %v", err)
		}
		if sqlDB, err := wipe.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}

	db, err := database.Open(cfg)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql database: %v", err)
	}
	// Close the handle before t.TempDir cleans up the SQLite file (Windows
	// refuses to delete files that are still open).
	t.Cleanup(func() { _ = sqlDB.Close() })

	return router.New(db, cfg, storage.NewLocal(cfg.UploadDir)), cfg, db
}

func do(t *testing.T, h http.Handler, method, path, token string, body any, wantStatus int) map[string]any {
	t.Helper()

	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}

	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != wantStatus {
		t.Fatalf("%s %s: status %d, want %d; body=%s", method, path, rec.Code, wantStatus, rec.Body.String())
	}
	if rec.Body.Len() == 0 {
		return nil
	}

	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: decode response: %v; body=%s", method, path, err, rec.Body.String())
	}
	return out
}

func dataObject(t *testing.T, resp map[string]any) map[string]any {
	t.Helper()
	data, ok := resp["data"].(map[string]any)
	if !ok {
		t.Fatalf("response has no object data: %#v", resp)
	}
	return data
}

func dataArray(t *testing.T, resp map[string]any) []any {
	t.Helper()
	data, ok := resp["data"].([]any)
	if !ok {
		t.Fatalf("response has no array data: %#v", resp)
	}
	return data
}

func login(t *testing.T, h http.Handler, email, password string) map[string]any {
	t.Helper()
	return dataObject(t, do(t, h, http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"email":    email,
		"password": password,
	}, http.StatusOK))
}

func accessToken(t *testing.T, data map[string]any) string {
	t.Helper()
	token, _ := data["accessToken"].(string)
	if token == "" {
		t.Fatalf("missing accessToken in %#v", data)
	}
	return token
}

func nextValidSchedule() string {
	scheduled := time.Now().Add(48 * time.Hour).Truncate(time.Hour)
	for scheduled.Weekday() == time.Sunday {
		scheduled = scheduled.Add(24 * time.Hour)
	}
	return scheduled.Format(time.RFC3339)
}

func TestHealthAndPublicCatalog(t *testing.T) {
	handler, _ := newTestServer(t)

	health := do(t, handler, http.MethodGet, "/healthz", "", nil, http.StatusOK)
	if dataObject(t, health)["status"] != "ok" {
		t.Fatalf("unexpected health payload: %#v", health)
	}
	do(t, handler, http.MethodGet, "/readyz", "", nil, http.StatusOK)

	catalog := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/catalog", "", nil, http.StatusOK))
	// Detail is quoted by the shops, so it is not in the fixed-price catalog.
	if services, _ := catalog["services"].([]any); len(services) != 4 {
		t.Fatalf("expected 4 seeded services, got %#v", catalog["services"])
	}
	if addOns, _ := catalog["addOns"].([]any); len(addOns) != 4 {
		t.Fatalf("expected 4 seeded add-ons, got %#v", catalog["addOns"])
	}

	coupon := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/catalog/coupons/validate", "", map[string]any{
		"code": "bemvindo10",
	}, http.StatusOK))
	if coupon["valid"] != true {
		t.Fatalf("expected coupon to be valid: %#v", coupon)
	}

	configResp := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/config", "", nil, http.StatusOK))
	if configResp["stripeEnabled"] != false {
		t.Fatalf("expected stripe to be disabled in tests: %#v", configResp)
	}

	providers := do(t, handler, http.MethodGet, "/api/v1/providers?available=true", "", nil, http.StatusOK)
	if _, ok := providers["meta"]; !ok {
		t.Fatalf("expected pagination meta: %#v", providers)
	}
	if len(dataArray(t, providers)) == 0 {
		t.Fatal("expected at least one seeded provider")
	}
}

func TestAuthLifecycle(t *testing.T) {
	handler, _ := newTestServer(t)

	registered := do(t, handler, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"name":     "Novo Cliente",
		"email":    "novo@example.com",
		"phone":    "11999990000",
		"password": "secret123",
	}, http.StatusCreated)
	session := dataObject(t, registered)
	token := accessToken(t, session)
	if session["refreshToken"] == "" {
		t.Fatal("expected refresh token on register")
	}

	me := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/users/me", token, nil, http.StatusOK))
	if me["email"] != "novo@example.com" {
		t.Fatalf("unexpected user: %#v", me)
	}

	// Rotating refresh tokens: the new pair must work.
	refreshed := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/auth/refresh", "", map[string]any{
		"refreshToken": session["refreshToken"],
	}, http.StatusOK))
	rotatedToken := accessToken(t, refreshed)

	// Profile update.
	updated := dataObject(t, do(t, handler, http.MethodPatch, "/api/v1/users/me", rotatedToken, map[string]any{
		"name": "Novo Cliente Editado",
	}, http.StatusOK))
	if updated["name"] != "Novo Cliente Editado" {
		t.Fatalf("profile not updated: %#v", updated)
	}

	// Password reset (the code is returned outside production, without e-mail).
	forgot := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/auth/forgot-password", "", map[string]any{
		"email": "novo@example.com",
	}, http.StatusOK))
	resetCode, _ := forgot["resetCode"].(string)
	if resetCode == "" {
		t.Fatalf("expected reset code outside production: %#v", forgot)
	}
	do(t, handler, http.MethodPost, "/api/v1/auth/reset-password", "", map[string]any{
		"email":       "Novo@Example.com",
		"code":        resetCode,
		"newPassword": "newsecret123",
	}, http.StatusOK)

	login(t, handler, "novo@example.com", "newsecret123")

	// Old password no longer works.
	do(t, handler, http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"email":    "novo@example.com",
		"password": "secret123",
	}, http.StatusUnauthorized)

	// Logout revokes the refresh token.
	do(t, handler, http.MethodPost, "/api/v1/auth/logout", "", map[string]any{
		"refreshToken": refreshed["refreshToken"],
	}, http.StatusNoContent)
	do(t, handler, http.MethodPost, "/api/v1/auth/refresh", "", map[string]any{
		"refreshToken": refreshed["refreshToken"],
	}, http.StatusUnauthorized)
}

func TestBookingFlowEndToEnd(t *testing.T) {
	handler, _ := newTestServer(t)

	customer := login(t, handler, "demo@washhome.com", "123456")
	customerToken := accessToken(t, customer)

	// Seeded demo data already contains a vehicle and an address.
	vehicles := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/vehicles", customerToken, nil, http.StatusOK))
	if len(vehicles) == 0 {
		t.Fatal("expected a seeded vehicle for the demo customer")
	}
	vehicleID := vehicles[0].(map[string]any)["id"].(string)

	addresses := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/addresses", customerToken, nil, http.StatusOK))
	if len(addresses) == 0 {
		t.Fatal("expected a seeded address for the demo customer")
	}
	addressID := addresses[0].(map[string]any)["id"].(string)

	// Vehicle CRUD on the customer account.
	createdVehicle := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/vehicles", customerToken, map[string]any{
		"brand":     "Toyota",
		"model":     "Corolla",
		"color":     "Branco",
		"plate":     "XYZ-9A99",
		"type":      "sedan",
		"isPrimary": false,
	}, http.StatusCreated))
	createdVehicleID := createdVehicle["id"].(string)
	do(t, handler, http.MethodGet, "/api/v1/vehicles/"+createdVehicleID, customerToken, nil, http.StatusOK)
	do(t, handler, http.MethodPut, "/api/v1/vehicles/"+createdVehicleID, customerToken, map[string]any{
		"brand":     "Toyota",
		"model":     "Corolla Cross",
		"color":     "Preto",
		"plate":     "XYZ-9A99",
		"type":      "suv",
		"isPrimary": false,
	}, http.StatusOK)
	do(t, handler, http.MethodPost, "/api/v1/vehicles/"+createdVehicleID+"/primary", customerToken, nil, http.StatusOK)

	// Address CRUD on the customer account.
	createdAddress := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/addresses", customerToken, map[string]any{
		"label":            "Trabalho",
		"kind":             "work",
		"street":           "Avenida Paulista",
		"number":           "1000",
		"district":         "Bela Vista",
		"city":             "São Paulo",
		"state":            "SP",
		"zip":              "01310100",
		"lat":              -23.5613,
		"lng":              -46.6565,
		"hasWaterAndPower": true,
	}, http.StatusCreated))
	createdAddressID := createdAddress["id"].(string)
	do(t, handler, http.MethodGet, "/api/v1/addresses/"+createdAddressID, customerToken, nil, http.StatusOK)
	do(t, handler, http.MethodDelete, "/api/v1/addresses/"+createdAddressID, customerToken, nil, http.StatusNoContent)

	// Create the order. Price = (7000 * 1.15) + 4000 = 12050, minus 10% = 10845.
	createdOrder := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/orders", customerToken, map[string]any{
		"vehicleId":     vehicleID,
		"addressId":     addressID,
		"serviceId":     "srv-completa",
		"addOnIds":      []string{"add-motor"},
		"scheduledAt":   nextValidSchedule(),
		"paymentMethod": "pix",
		"couponCode":    "BEMVINDO10",
	}, http.StatusCreated))
	orderID := createdOrder["id"].(string)
	if got := createdOrder["priceCents"].(float64); got != 12050 {
		t.Fatalf("unexpected price: %v", got)
	}
	if got := createdOrder["discountCents"].(float64); got != 1205 {
		t.Fatalf("unexpected discount: %v", got)
	}
	if got := createdOrder["totalCents"].(float64); got != 10845 {
		t.Fatalf("unexpected total: %v", got)
	}

	// A customer cannot accept orders.
	do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/accept", customerToken, nil, http.StatusForbidden)

	providerToken := accessToken(t, login(t, handler, "provider@washhome.com", "123456"))

	available := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/provider/orders/available", providerToken, nil, http.StatusOK))
	if len(available) == 0 {
		t.Fatal("expected the new order in the provider's available list")
	}

	accepted := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/accept", providerToken, nil, http.StatusOK))
	if accepted["status"] != "accepted" {
		t.Fatalf("unexpected status after accept: %#v", accepted["status"])
	}

	do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/location", providerToken, map[string]any{
		"lat": -23.59,
		"lng": -46.63,
	}, http.StatusOK)

	// The customer only sees the completion code once the wash is under way.
	if code := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/orders/"+orderID, customerToken, nil, http.StatusOK))["completionCode"]; code != nil {
		t.Fatalf("code shown before washing: %#v", code)
	}
	for _, want := range []string{"onTheWay", "arrived", "washing"} {
		advanced := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/advance", providerToken, nil, http.StatusOK))
		if advanced["status"] != want {
			t.Fatalf("expected status %q, got %#v", want, advanced["status"])
		}
	}

	// Completing needs the customer's code: no plain advance, no wrong code.
	do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/advance", providerToken, nil, http.StatusConflict)
	do(t, handler, http.MethodPatch, "/api/v1/orders/"+orderID+"/status", providerToken, map[string]any{"status": "completed"}, http.StatusConflict)
	washerView := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/orders/"+orderID, providerToken, nil, http.StatusOK))
	if washerView["completionCode"] != nil || washerView["completionAttemptsLeft"].(float64) != 5 {
		t.Fatalf("unexpected washer view: code=%#v attempts=%#v", washerView["completionCode"], washerView["completionAttemptsLeft"])
	}
	do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/complete", providerToken, map[string]any{"code": "ZZZZZZ"}, http.StatusUnprocessableEntity)
	completed := completeWithCode(t, handler, orderID, customerToken, providerToken)
	if completed["status"] != "completed" {
		t.Fatalf("expected completed, got %#v", completed["status"])
	}

	// New orders can't be paid in cash any more.
	do(t, handler, http.MethodPost, "/api/v1/orders", customerToken, map[string]any{
		"vehicleId": vehicleID, "addressId": addressID, "serviceId": "srv-simples",
		"scheduledAt": nextValidSchedule(), "paymentMethod": "cash",
	}, http.StatusUnprocessableEntity)

	// Review the completed order.
	do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/review", customerToken, map[string]any{
		"rating":  5,
		"tags":    []string{"pontual", "cuidadoso"},
		"comment": "Excelente atendimento",
	}, http.StatusCreated)
	review := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/orders/"+orderID+"/review", customerToken, nil, http.StatusOK))
	if review["rating"].(float64) != 5 {
		t.Fatalf("unexpected review: %#v", review)
	}

	// Earnings only count paid orders (this one was never paid, there is no Stripe here).
	do(t, handler, http.MethodGet, "/api/v1/provider/earnings", providerToken, nil, http.StatusOK)

	// Provider profile and public listing.
	profile := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/provider/me", providerToken, nil, http.StatusOK))
	providerID := profile["id"].(string)
	do(t, handler, http.MethodGet, "/api/v1/providers/"+providerID, "", nil, http.StatusOK)

	// Availability toggle.
	do(t, handler, http.MethodPost, "/api/v1/provider/me/availability", providerToken, map[string]any{
		"isAvailable": false,
	}, http.StatusOK)
}

func TestAdminStats(t *testing.T) {
	handler, _ := newTestServer(t)

	customerToken := accessToken(t, login(t, handler, "demo@washhome.com", "123456"))
	providerToken := accessToken(t, login(t, handler, "provider@washhome.com", "123456"))
	adminToken := accessToken(t, login(t, handler, "admin@washhome.com", "123456"))

	do(t, handler, http.MethodGet, "/api/v1/admin/stats", customerToken, nil, http.StatusForbidden)
	do(t, handler, http.MethodGet, "/api/v1/admin/stats", providerToken, nil, http.StatusForbidden)
	do(t, handler, http.MethodGet, "/api/v1/admin/stats?groupBy=year", adminToken, nil, http.StatusBadRequest)
	do(t, handler, http.MethodGet, "/api/v1/admin/stats?from=2026-02-10&to=2026-02-01", adminToken, nil, http.StatusBadRequest)

	vehicleID := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/vehicles", customerToken, nil, http.StatusOK))[0].(map[string]any)["id"]
	addressID := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/addresses", customerToken, nil, http.StatusOK))[0].(map[string]any)["id"]
	newOrder := func() string {
		return dataObject(t, do(t, handler, http.MethodPost, "/api/v1/orders", customerToken, map[string]any{
			"vehicleId": vehicleID, "addressId": addressID, "serviceId": "srv-completa",
			"addOnIds": []string{"add-motor"}, "scheduledAt": nextValidSchedule(),
			"paymentMethod": "pix", "couponCode": "BEMVINDO10",
		}, http.StatusCreated))["id"].(string)
	}

	// One cancelled order, then one completed (10845 cents): cancelling gives the coupon back.
	cancelled := newOrder()
	do(t, handler, http.MethodPost, "/api/v1/orders/"+cancelled+"/cancel", customerToken, map[string]any{}, http.StatusOK)
	completed := newOrder()
	do(t, handler, http.MethodPost, "/api/v1/orders/"+completed+"/accept", providerToken, nil, http.StatusOK)
	for i := 0; i < 3; i++ {
		do(t, handler, http.MethodPost, "/api/v1/orders/"+completed+"/advance", providerToken, nil, http.StatusOK)
	}
	completeWithCode(t, handler, completed, customerToken, providerToken)

	stats := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/admin/stats?groupBy=week", adminToken, nil, http.StatusOK))
	totals := stats["totals"].(map[string]any)
	if totals["orders"].(float64) != 2 || totals["completed"].(float64) != 1 || totals["cancelled"].(float64) != 1 {
		t.Fatalf("unexpected totals: %#v", totals)
	}
	if totals["revenueCents"].(float64) != 10845 || totals["averageTicket"].(float64) != 108.45 {
		t.Fatalf("unexpected revenue: %#v", totals)
	}
	var seriesOrders float64
	for _, p := range stats["series"].([]any) {
		seriesOrders += p.(map[string]any)["orders"].(float64)
	}
	if seriesOrders != 2 {
		t.Fatalf("series should add up to 2 orders, got %v", seriesOrders)
	}
	top := stats["topWashers"].([]any)
	if len(top) != 1 || top[0].(map[string]any)["completedOrders"].(float64) != 1 {
		t.Fatalf("unexpected top washers: %#v", top)
	}
}

// completeWithCode reads the code the customer sees and gives it to the Washer.
func completeWithCode(t *testing.T, h http.Handler, orderID, customerToken, providerToken string) map[string]any {
	t.Helper()
	code, _ := dataObject(t, do(t, h, http.MethodGet, "/api/v1/orders/"+orderID, customerToken, nil, http.StatusOK))["completionCode"].(string)
	if len(code) != 6 {
		t.Fatalf("expected a 6-character completion code, got %q", code)
	}
	return dataObject(t, do(t, h, http.MethodPost, "/api/v1/orders/"+orderID+"/complete", providerToken, map[string]any{"code": code}, http.StatusOK))
}

// A 1x1 PNG, enough for the server's content sniffing.
var tinyPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

func postDispute(t *testing.T, h http.Handler, orderID, token, reason string, photo []byte, wantStatus int) map[string]any {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	_ = w.WriteField("reason", reason)
	part, _ := w.CreateFormFile("photos", "carro.png")
	_, _ = part.Write(photo)
	_ = w.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/orders/"+orderID+"/completion-dispute", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		t.Fatalf("dispute: status %d, want %d; body=%s", rec.Code, wantStatus, rec.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func TestCompletionLockAndSupportDispute(t *testing.T) {
	handler, _ := newTestServer(t)
	customerToken := accessToken(t, login(t, handler, "demo@washhome.com", "123456"))
	providerToken := accessToken(t, login(t, handler, "provider@washhome.com", "123456"))
	adminToken := accessToken(t, login(t, handler, "admin@washhome.com", "123456"))

	vehicleID := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/vehicles", customerToken, nil, http.StatusOK))[0].(map[string]any)["id"]
	addressID := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/addresses", customerToken, nil, http.StatusOK))[0].(map[string]any)["id"]
	orderID := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/orders", customerToken, map[string]any{
		"vehicleId": vehicleID, "addressId": addressID, "serviceId": "srv-simples",
		"scheduledAt": nextValidSchedule(), "paymentMethod": "pix",
	}, http.StatusCreated))["id"].(string)
	do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/accept", providerToken, nil, http.StatusOK)

	// No dispute before the wash starts.
	postDispute(t, handler, orderID, providerToken, "Cliente não passou o código.", tinyPNG, http.StatusConflict)
	for i := 0; i < 3; i++ {
		do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/advance", providerToken, nil, http.StatusOK)
	}

	// Five wrong codes lock completion, even with the right code afterwards.
	for i := 0; i < 4; i++ {
		do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/complete", providerToken, map[string]any{"code": "ZZZZZZ"}, http.StatusUnprocessableEntity)
	}
	do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/complete", providerToken, map[string]any{"code": "ZZZZZZ"}, http.StatusForbidden)
	code := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/orders/"+orderID, customerToken, nil, http.StatusOK))["completionCode"].(string)
	do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/complete", providerToken, map[string]any{"code": code}, http.StatusForbidden)

	// Photos must be real images; then support reviews.
	postDispute(t, handler, orderID, providerToken, "Cliente não passou o código.", []byte("not an image"), http.StatusUnprocessableEntity)
	dispute := dataObject(t, postDispute(t, handler, orderID, providerToken, "Cliente não passou o código.", tinyPNG, http.StatusCreated))
	postDispute(t, handler, orderID, providerToken, "Cliente não passou o código.", tinyPNG, http.StatusConflict)

	photo := dispute["photos"].([]any)[0].(string)
	for token, want := range map[string]int{customerToken: http.StatusNotFound, providerToken: http.StatusOK, adminToken: http.StatusOK} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/"+photo, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("photo: status %d, want %d", rec.Code, want)
		}
	}

	pending := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/admin/disputes", adminToken, nil, http.StatusOK))
	if len(pending) != 1 {
		t.Fatalf("expected one pending dispute, got %d", len(pending))
	}
	do(t, handler, http.MethodPost, "/api/v1/admin/disputes/"+dispute["id"].(string)+"/reject", adminToken, map[string]any{}, http.StatusUnprocessableEntity)
	do(t, handler, http.MethodPost, "/api/v1/admin/disputes/"+dispute["id"].(string)+"/approve", providerToken, map[string]any{}, http.StatusForbidden)
	do(t, handler, http.MethodPost, "/api/v1/admin/disputes/"+dispute["id"].(string)+"/approve", adminToken, map[string]any{"note": "Fotos conferem."}, http.StatusOK)

	order := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/orders/"+orderID, providerToken, nil, http.StatusOK))
	if order["status"] != "completed" || order["completionDispute"].(map[string]any)["status"] != "approved" {
		t.Fatalf("expected approved completion, got status=%#v dispute=%#v", order["status"], order["completionDispute"])
	}
}

func putPhoto(t *testing.T, h http.Handler, token string, photo []byte, wantStatus int) map[string]any {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, _ := w.CreateFormFile("photo", "eu.png")
	_, _ = part.Write(photo)
	_ = w.Close()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/users/me/photo", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		t.Fatalf("photo upload: status %d, want %d; body=%s", rec.Code, wantStatus, rec.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func getMedia(h http.Handler, photoURL string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/"+photoURL, nil))
	return rec
}

func TestProfilePhotoUpload(t *testing.T) {
	handler, _ := newTestServer(t)
	token := accessToken(t, login(t, handler, "demo@washhome.com", "123456"))
	userID := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/users/me", token, nil, http.StatusOK))["id"].(string)

	first := dataObject(t, putPhoto(t, handler, token, tinyPNG, http.StatusOK))["photoUrl"].(string)
	if want := "media/avatars/" + userID + "/"; len(first) <= len(want) || first[:len(want)] != want {
		t.Fatalf("photoUrl = %q, want prefix %q", first, want)
	}
	rec := getMedia(handler, first) // public: no token
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), tinyPNG) {
		t.Fatalf("GET photo: status %d, type %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	// A new upload gets a new name and removes the previous file.
	second := dataObject(t, putPhoto(t, handler, token, tinyPNG, http.StatusOK))["photoUrl"].(string)
	if second == first {
		t.Fatal("second upload reused the photo URL")
	}
	if rec := getMedia(handler, first); rec.Code != http.StatusNotFound {
		t.Fatalf("old photo: status %d, want 404", rec.Code)
	}

	// Only real images are accepted, whatever the file name says.
	putPhoto(t, handler, token, []byte("not an image at all"), http.StatusUnprocessableEntity)

	// Dispute photos are never reachable through the public media route.
	if rec := getMedia(handler, "media/avatars/..%2Fdisputes/x.png"); rec.Code == http.StatusOK {
		t.Fatal("public media route served a file outside avatars")
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/users/me/photo", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	del := httptest.NewRecorder()
	handler.ServeHTTP(del, req)
	if del.Code != http.StatusOK {
		t.Fatalf("delete photo: status %d", del.Code)
	}
	var out map[string]any
	_ = json.Unmarshal(del.Body.Bytes(), &out)
	if url, _ := dataObject(t, out)["photoUrl"].(string); url != "" {
		t.Fatalf("photoUrl after delete = %q", url)
	}
	if rec := getMedia(handler, second); rec.Code != http.StatusNotFound {
		t.Fatalf("deleted photo: status %d, want 404", rec.Code)
	}
}

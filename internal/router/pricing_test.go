package router_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/services"
	"gorm.io/gorm"
)

const pricingPath = "/api/v1/admin/pricing"

type pricingEnv struct {
	t               *testing.T
	h               http.Handler
	db              *gorm.DB
	admin, customer string
}

func newPricingEnv(t *testing.T) pricingEnv {
	h, _, db := newTestEnv(t)
	return pricingEnv{t, h, db, accessToken(t, login(t, h, "admin@washhome.com", "123456")), accessToken(t, login(t, h, "demo@washhome.com", "123456"))}
}

func (e pricingEnv) version() string {
	return dataObject(e.t, do(e.t, e.h, http.MethodGet, pricingPath, e.admin, nil, http.StatusOK))["version"].(string)
}

func (e pricingEnv) save(changes map[string]any, want int) map[string]any {
	e.t.Helper()
	if changes["version"] == nil {
		changes["version"] = e.version()
	}
	return do(e.t, e.h, http.MethodPut, pricingPath, e.admin, changes, want)
}

func (e pricingEnv) activate(code string) {
	e.t.Helper()
	do(e.t, e.h, http.MethodPatch, pricingPath+"/countries/"+code, e.admin, map[string]any{"active": true}, http.StatusOK)
}

// wash is the hatch price of a service for customers of a country.
func (e pricingEnv) wash(country, id string) float64 {
	e.t.Helper()
	catalog := dataObject(e.t, do(e.t, e.h, http.MethodGet, "/api/v1/catalog?country="+country, "", nil, http.StatusOK))
	for _, s := range catalog["services"].([]any) {
		if s := s.(map[string]any); s["id"] == id {
			return s["prices"].(map[string]any)["hatch"].(float64)
		}
	}
	e.t.Fatalf("no service %s", id)
	return 0
}

func (e pricingEnv) address(country, state, zip string) string {
	e.t.Helper()
	return dataObject(e.t, do(e.t, e.h, http.MethodPost, "/api/v1/addresses", e.customer, map[string]any{
		"label": "Trip", "kind": "other", "street": "Main St", "number": "1", "city": "City", "state": state, "zip": zip, "country": country,
	}, http.StatusCreated))["id"].(string)
}

func (e pricingEnv) vehicle() string {
	return dataArray(e.t, do(e.t, e.h, http.MethodGet, "/api/v1/vehicles", e.customer, nil, http.StatusOK))[0].(map[string]any)["id"].(string)
}

func price(id string, cents int) []any {
	return []any{map[string]any{"id": id, "basePriceCents": cents}}
}

func TestPricingIsForAdminsOnly(t *testing.T) {
	e := newPricingEnv(t)
	provider := accessToken(t, login(t, e.h, "provider@washhome.com", "123456"))
	sponsor := accessToken(t, login(t, e.h, "sponsor@washhome.com", "123456"))
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, ""}, {http.MethodPut, ""}, {http.MethodPost, "/preview"}, {http.MethodGet, "/history"},
		{http.MethodPost, "/countries"}, {http.MethodPatch, "/countries/US"}, {http.MethodDelete, "/countries/US"},
	} {
		do(t, e.h, r.method, pricingPath+r.path, "", nil, http.StatusUnauthorized)
		for _, token := range []string{e.customer, provider, sponsor} {
			do(t, e.h, r.method, pricingPath+r.path, token, nil, http.StatusForbidden)
		}
	}
}

func TestPricesFollowTheBase(t *testing.T) {
	e := newPricingEnv(t)
	for _, code := range []string{"US", "PT", "JP", "KR"} {
		do(t, e.h, http.MethodGet, "/api/v1/catalog?country="+code, "", nil, http.StatusUnprocessableEntity)
		e.activate(code)
	}
	if n := len(dataArray(t, do(t, e.h, http.MethodGet, "/api/v1/countries", "", nil, http.StatusOK))); n != 5 {
		t.Fatalf("5 countries should be on sale, got %d", n)
	}
	// Lavagem Simples from R$ 40 to R$ 100: more than 30%, so it asks again.
	if code := e.save(map[string]any{"services": price("srv-simples", 10000)}, http.StatusConflict)["error"].(map[string]any)["code"]; code != "large_change" {
		t.Fatalf("got %v", code)
	}
	if e.wash("BR", "srv-simples") != 4000 {
		t.Fatal("a refused change must not be saved")
	}
	preview := dataObject(t, do(t, e.h, http.MethodPost, pricingPath+"/preview", e.admin, map[string]any{"services": price("srv-simples", 10000)}, http.StatusOK))
	if len(preview["changes"].([]any)) != 5 || e.wash("BR", "srv-simples") != 4000 {
		t.Fatalf("the preview changes 5 countries and saves nothing: %#v", preview["changes"])
	}
	e.save(map[string]any{"services": price("srv-simples", 10000), "confirmLargeChange": true}, http.StatusOK)
	for code, want := range map[string]float64{"BR": 10000, "US": 4000, "PT": 2550, "JP": 3900, "KR": 39000} {
		if got := e.wash(code, "srv-simples"); got != want {
			t.Errorf("%s: got %v, want %v", code, got, want)
		}
	}
	e.save(map[string]any{"services": price("srv-simples", 11000)}, http.StatusOK)
	if got := e.wash("US", "srv-simples"); got != 4400 {
		t.Errorf("R$ 110 in the USA: %v", got)
	}

	// A minimum price holds; the history says who, when, before and after.
	e.save(map[string]any{"confirmLargeChange": true, "countries": []any{map[string]any{"code": "US", "rate": "0.2", "factor": "2", "minPrice": 6000, "roundTo": 10}}}, http.StatusOK)
	if got := e.wash("US", "srv-simples"); got != 6000 {
		t.Errorf("minimum: %v", got)
	}
	last := dataArray(t, do(t, e.h, http.MethodGet, pricingPath+"/history", e.admin, nil, http.StatusOK))[0].(map[string]any)
	if last["field"] != "minPrice" || last["oldValue"] != "0" || last["newValue"] != "6000" || last["userName"] != "Admin Wash Home" {
		t.Errorf("history: %#v", last)
	}
}

func TestPricingValidation(t *testing.T) {
	e := newPricingEnv(t)
	stale := e.version()
	e.save(map[string]any{"services": price("srv-simples", 4100)}, http.StatusOK)
	e.save(map[string]any{"version": stale, "services": price("srv-simples", 4200)}, http.StatusConflict)
	e.save(map[string]any{"services": price("srv-simples", 0)}, http.StatusUnprocessableEntity)

	country := func(code, currency, rate, factor string, step int) map[string]any {
		return map[string]any{"code": code, "currency": currency, "rate": rate, "factor": factor, "roundTo": step}
	}
	for _, bad := range []map[string]any{
		country("MX", "MXN", "0", "1", 100), country("MX", "MXN", "-3", "1", 100), country("MX", "MXN", "3.4", "0", 100),
		country("MX", "XXX", "3.4", "1", 100), country("ZZ", "MXN", "3.4", "1", 100), country("KW", "KWD", "0.06", "1", 1),
	} {
		do(t, e.h, http.MethodPost, pricingPath+"/countries", e.admin, bad, http.StatusUnprocessableEntity)
	}
	e.save(map[string]any{"countries": []any{country("BR", "BRL", "2", "1", 1)}}, http.StatusUnprocessableEntity)
	do(t, e.h, http.MethodPatch, pricingPath+"/countries/BR", e.admin, map[string]any{"active": false}, http.StatusUnprocessableEntity)
	do(t, e.h, http.MethodDelete, pricingPath+"/countries/BR", e.admin, nil, http.StatusUnprocessableEntity)

	// Two countries with the same currency; a new one is for customers only once active.
	do(t, e.h, http.MethodPost, pricingPath+"/countries", e.admin, country("DE", "EUR", "0.17", "1.8", 10), http.StatusOK)
	do(t, e.h, http.MethodPost, pricingPath+"/countries", e.admin, country("DE", "EUR", "0.17", "1.8", 10), http.StatusConflict)
	do(t, e.h, http.MethodGet, "/api/v1/catalog?country=DE", "", nil, http.StatusUnprocessableEntity)
	do(t, e.h, http.MethodPost, "/api/v1/addresses", e.customer, map[string]any{
		"label": "Trip", "kind": "other", "street": "Weg", "number": "1", "city": "Berlin", "state": "Berlin", "zip": "10115", "country": "DE"}, http.StatusUnprocessableEntity)
	e.activate("DE")
	e.activate("PT")
	if de, pt := e.wash("DE", "srv-completa"), e.wash("PT", "srv-completa"); de != 2140 || pt != 1790 { // 21.42 and 17.85
		t.Errorf("Germany %v, Portugal %v", de, pt)
	}
	berlin := e.address("DE", "Berlin", "10115")
	do(t, e.h, http.MethodPost, "/api/v1/store/checkout", e.customer, map[string]any{"addressId": berlin, "paymentMethod": "creditCard"}, http.StatusUnprocessableEntity)
	do(t, e.h, http.MethodDelete, pricingPath+"/countries/DE", e.admin, nil, http.StatusConflict)
	do(t, e.h, http.MethodDelete, pricingPath+"/countries/KR", e.admin, nil, http.StatusOK)
}

func TestOrderInAnotherCurrency(t *testing.T) {
	e := newPricingEnv(t)
	vehicle := e.vehicle() // a sedan: x 1.15
	home := dataArray(t, do(t, e.h, http.MethodGet, "/api/v1/addresses", e.customer, nil, http.StatusOK))[0].(map[string]any)["id"].(string)
	items := []any{map[string]any{"vehicleId": vehicle, "serviceId": "srv-completa", "addOnIds": []string{"add-motor"}}}
	order := func(address, method string, total any, currency string, want int) map[string]any {
		t.Helper()
		body := map[string]any{"items": items, "addressId": address, "scheduledAt": nextValidSchedule(), "paymentMethod": method, "couponCode": ""}
		if total != nil {
			body["expectedTotalCents"], body["expectedCurrency"] = total, currency
		}
		return do(t, e.h, http.MethodPost, "/api/v1/orders", e.customer, body, want)
	}

	// Older apps send no total: fine in Brazil. This order must never change.
	old := dataObject(t, order(home, "pix", nil, "", http.StatusCreated))
	if old["totalCents"].(float64) != 12050 || old["currency"] != "BRL" || old["country"] != "BR" {
		t.Fatalf("order in Brazil: %#v", old)
	}

	e.activate("US")
	usa := e.address("US", "Florida", "33101")
	quote := dataObject(t, do(t, e.h, http.MethodPost, "/api/v1/orders/quote", e.customer, map[string]any{"items": items, "addressId": usa, "couponCode": "BEMVINDO10"}, http.StatusOK))
	// 80.50 x 0.4 = 32.20, 40 x 0.4 = 16.00, less 10%.
	if quote["subtotalCents"].(float64) != 4820 || quote["discountCents"].(float64) != 482 || quote["totalCents"].(float64) != 4338 || quote["currency"] != "USD" {
		t.Fatalf("quote: %#v", quote)
	}
	order(usa, "creditCard", nil, "", http.StatusUnprocessableEntity)
	order(usa, "pix", 4820, "USD", http.StatusUnprocessableEntity)
	for _, wrong := range []struct {
		total    int
		currency string
	}{{1, "USD"}, {4820, "BRL"}} {
		if code := order(usa, "creditCard", wrong.total, wrong.currency, http.StatusConflict)["error"].(map[string]any)["code"]; code != "price_changed" {
			t.Fatalf("got %v", code)
		}
	}
	made := dataObject(t, order(usa, "creditCard", 4820, "USD", http.StatusCreated))
	if made["total"].(float64) != 48.2 || made["currency"] != "USD" || made["country"] != "US" {
		t.Fatalf("order in the USA: %#v", made)
	}

	// The price changes while a customer is at the checkout: refused; the
	// confirmed orders keep amount, currency, rate and factor.
	e.save(map[string]any{"confirmLargeChange": true, "services": price("srv-completa", 14000),
		"countries": []any{map[string]any{"code": "US", "rate": "0.25", "factor": "3", "roundTo": 100}}}, http.StatusOK)
	order(usa, "creditCard", 4820, "USD", http.StatusConflict)
	for id, want := range map[string]float64{old["id"].(string): 12050, made["id"].(string): 4820} {
		got := dataObject(t, do(t, e.h, http.MethodGet, "/api/v1/orders/"+id, e.customer, nil, http.StatusOK))
		if got["totalCents"].(float64) != want {
			t.Errorf("order %s changed to %v", id, got["totalCents"])
		}
	}
	var row models.Order
	if err := e.db.First(&row, "id = ?", made["id"]).Error; err != nil || row.Rate != 200_000 || row.Factor != 2_000_000 {
		t.Errorf("rate and factor of the order: %d, %d, %v", row.Rate, row.Factor, err)
	}
	do(t, e.h, http.MethodDelete, pricingPath+"/countries/US", e.admin, nil, http.StatusConflict)

	// A Washer sees orders of the country where they work, and is paid in it.
	provider := accessToken(t, login(t, e.h, "provider@washhome.com", "123456"))
	available := func() []any {
		return dataArray(t, do(t, e.h, http.MethodGet, "/api/v1/provider/orders/available", provider, nil, http.StatusOK))
	}
	if list := available(); len(list) != 1 || list[0].(map[string]any)["id"] != old["id"] {
		t.Fatalf("in Brazil: %#v", list)
	}
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+made["id"].(string)+"/accept", provider, nil, http.StatusConflict)
	do(t, e.h, http.MethodPatch, "/api/v1/provider/me", provider, map[string]any{"country": "JP"}, http.StatusUnprocessableEntity)
	do(t, e.h, http.MethodPatch, "/api/v1/provider/me", provider, map[string]any{"country": "US"}, http.StatusOK)
	if list := available(); len(list) != 1 || list[0].(map[string]any)["earnings"].(float64) != 40.97 { // 48.20 less 15%
		t.Fatalf("in the USA: %#v", list)
	}

	// Reports and wallets never add two currencies.
	washer := row
	e.db.Model(&models.User{}).Where("email = ?", "provider@washhome.com").Pluck("id", &washer.CustomerID)
	done := time.Now().Add(-8 * 24 * time.Hour)
	e.db.Model(&models.Order{}).Where("id IN ?", []any{old["id"], made["id"]}).Updates(map[string]any{"status": models.OrderCompleted, "provider_id": washer.CustomerID, "completed_at": done})
	for currency, want := range map[string]float64{"BRL": 120.5, "USD": 48.2} {
		stats := dataObject(t, do(t, e.h, http.MethodGet, "/api/v1/admin/stats?currency="+currency, e.admin, nil, http.StatusOK))
		totals := stats["totals"].(map[string]any)
		if totals["revenue"].(float64) != want || totals["orders"].(float64) != 1 || len(stats["currencies"].([]any)) != 2 {
			t.Errorf("%s: %#v", currency, stats)
		}
	}
	for currency, amount := range map[string]int64{"BRL": 10243, "USD": 4097} {
		e.db.Create(&models.WalletEntry{ProviderID: washer.CustomerID, Kind: models.EntryServiceCredit, AmountCents: amount, Currency: currency, AvailableAt: done})
	}
	wallet := dataObject(t, do(t, e.h, http.MethodGet, "/api/v1/provider/wallet", provider, nil, http.StatusOK))
	others := wallet["otherBalances"].([]any)
	if wallet["balanceCents"].(float64) != 10243 || len(others) != 1 || others[0].(map[string]any)["availableCents"].(float64) != 4097 {
		t.Errorf("wallet: %#v", wallet)
	}
	wednesday := services.WeekStart(time.Now()).AddDate(0, 0, 7).Add(12 * time.Hour)
	job := services.NewWalletService(e.db, services.ManualPix{})
	job.RunPayouts(t.Context(), wednesday)
	job.RunPayouts(t.Context(), wednesday)
	var payouts []models.WalletPayout
	e.db.Order("currency").Find(&payouts)
	if len(payouts) != 2 || payouts[0].AmountCents != 10243 || payouts[1].Currency != "USD" || payouts[1].AmountCents != 4097 || payouts[1].PixKey != "" {
		t.Errorf("payouts: %#v", payouts)
	}
}

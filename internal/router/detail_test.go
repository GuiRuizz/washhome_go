package router_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/washhome/api/internal/services"
)

// fakeBrasilAPI answers CNPJ lookups from a fixed list; any other CNPJ is not
// found, and "down" makes every lookup fail.
func fakeBrasilAPI(t *testing.T, companies map[string]map[string]any) (url string, down *bool) {
	t.Helper()
	down = new(bool)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if *down {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		company, ok := companies[strings.TrimPrefix(r.URL.Path, "/api/cnpj/v1/")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(company)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, down
}

func shopBody(cnpj string) map[string]any {
	return map[string]any{
		"cnpj": cnpj, "brandName": "Brilho Total", "street": "Rua A", "number": "10",
		"district": "Centro", "city": "São Paulo", "state": "sp", "zip": "01000-000",
		"openDays": "123456", "opensAt": "08:00", "closesAt": "18:00",
		"drivers": 1, "services": []string{"Polimento", " Vitrificação "},
	}
}

// detailPickup is 10:00 in São Paulo, n+2 weekdays ahead, so each call with
// another n is inside the demo Costa Detail's hours and far from the others.
func detailPickup(n int) string {
	loc, _ := time.LoadLocation("America/Sao_Paulo")
	day := time.Now().In(loc).AddDate(0, 0, 2)
	for i := 0; ; day = day.AddDate(0, 0, 1) {
		if day.Weekday() == time.Sunday || day.Weekday() == time.Saturday {
			continue
		}
		if i == n {
			break
		}
		i++
	}
	return time.Date(day.Year(), day.Month(), day.Day(), 10, 0, 0, 0, loc).Format(time.RFC3339)
}

func shopIDs(t *testing.T, h http.Handler, token string) map[string]bool {
	t.Helper()
	ids := map[string]bool{}
	for _, s := range dataArray(t, do(t, h, http.MethodGet, "/api/v1/detail-shops?pickupAt="+url.QueryEscape(detailPickup(0)), token, nil, http.StatusOK)) {
		ids[s.(map[string]any)["id"].(string)] = true
	}
	return ids
}

func TestDetailShopNeedsActiveCNPJWithCNAEAndAdminApproval(t *testing.T) {
	h, cfg, _ := newTestEnv(t)
	var down *bool
	cfg.BrasilAPIURL, down = fakeBrasilAPI(t, map[string]map[string]any{
		// The accepted CNAE as a secondary activity is enough.
		"11444777000161": {"descricao_situacao_cadastral": "ATIVA", "razao_social": "BRILHO TOTAL LTDA", "cnae_fiscal": 4781400,
			"cnaes_secundarios": []map[string]any{{"codigo": 4520005}}},
		"22333444000181": {"descricao_situacao_cadastral": "BAIXADA", "cnae_fiscal": 4520005},
		"33444555000181": {"descricao_situacao_cadastral": "ATIVA", "cnae_fiscal": 4781400, "cnaes_secundarios": []map[string]any{}},
	})
	washer := newWasher(t, h, "detail@washhome.com", "(11) 95555-4444")
	customer := accessToken(t, login(t, h, "demo@washhome.com", "123456"))
	admin := accessToken(t, login(t, h, "admin@washhome.com", "123456"))

	do(t, h, http.MethodGet, "/api/v1/provider/detail-shop", washer, nil, http.StatusNotFound)
	do(t, h, http.MethodPut, "/api/v1/provider/detail-shop", washer, shopBody("11.444.777/0001-62"), http.StatusUnprocessableEntity) // typo
	do(t, h, http.MethodPut, "/api/v1/provider/detail-shop", washer, shopBody("44555666000181"), http.StatusUnprocessableEntity)     // not found
	do(t, h, http.MethodPut, "/api/v1/provider/detail-shop", washer, shopBody("22333444000181"), http.StatusUnprocessableEntity)     // not active
	do(t, h, http.MethodPut, "/api/v1/provider/detail-shop", washer, shopBody("33444555000181"), http.StatusUnprocessableEntity)     // no CNAE
	*down = true
	do(t, h, http.MethodPut, "/api/v1/provider/detail-shop", washer, shopBody("11444777000161"), http.StatusServiceUnavailable)
	*down = false
	// The demo shop's CNPJ belongs to another Washer.
	do(t, h, http.MethodPut, "/api/v1/provider/detail-shop", washer, shopBody("11222333000181"), http.StatusConflict)

	shop := dataObject(t, do(t, h, http.MethodPut, "/api/v1/provider/detail-shop", washer, shopBody("11.444.777/0001-61"), http.StatusOK))
	if shop["status"] != "pending" || shop["cnpj"] != "11444777000161" || shop["cnae"] != "4520005" || shop["legalName"] != "BRILHO TOTAL LTDA" || shop["state"] != "SP" {
		t.Fatalf("unexpected shop: %#v", shop)
	}
	id := shop["id"].(string)
	if shopIDs(t, h, customer)[id] {
		t.Fatal("a pending shop must not be listed to customers")
	}

	pending := dataArray(t, do(t, h, http.MethodGet, "/api/v1/admin/detail-shops", admin, nil, http.StatusOK))
	if len(pending) != 1 || pending[0].(map[string]any)["owner"] == nil {
		t.Fatalf("admin should see the pending shop and its owner: %#v", pending)
	}
	do(t, h, http.MethodPost, "/api/v1/admin/detail-shops/"+id+"/review", admin, map[string]any{"approve": false}, http.StatusUnprocessableEntity)
	do(t, h, http.MethodPost, "/api/v1/admin/detail-shops/"+id+"/review", customer, map[string]any{"approve": true}, http.StatusForbidden)
	do(t, h, http.MethodPost, "/api/v1/admin/detail-shops/"+id+"/review", admin, map[string]any{"approve": true}, http.StatusOK)
	do(t, h, http.MethodPost, "/api/v1/admin/detail-shops/"+id+"/review", admin, map[string]any{"approve": true}, http.StatusConflict)

	if !shopIDs(t, h, customer)[id] {
		t.Fatal("an approved shop should be listed")
	}
	do(t, h, http.MethodPut, "/api/v1/provider/detail-shop", washer, shopBody("11444777000161"), http.StatusConflict) // approved: locked
	do(t, h, http.MethodPost, "/api/v1/provider/me/availability", washer, map[string]any{"isAvailable": false}, http.StatusOK)
	if shopIDs(t, h, customer)[id] {
		t.Fatal("a shop whose Washer is unavailable must not be listed")
	}
}

type detailEnv struct {
	*deadlineEnv
	shopID  string
	cars    []any
	pickups int
}

// newDetailEnv uses the demo shop (owned by the demo Washer) and gives the
// demo customer a second car.
func newDetailEnv(t *testing.T) *detailEnv {
	t.Helper()
	e := &detailEnv{deadlineEnv: newDeadlineEnv(t)}
	shops := dataArray(t, do(t, e.h, http.MethodGet, "/api/v1/detail-shops?pickupAt="+url.QueryEscape(detailPickup(0))+"&addressId="+e.address.(string), e.customer, nil, http.StatusOK))
	for _, s := range shops {
		if shop := s.(map[string]any); shop["brandName"] == "Costa Detail" && shop["distanceKm"] != nil {
			e.shopID = shop["id"].(string)
		}
	}
	if e.shopID == "" {
		t.Fatalf("expected the demo Costa Detail with its distance: %#v", shops)
	}
	suv := dataObject(t, do(t, e.h, http.MethodPost, "/api/v1/vehicles", e.customer, map[string]any{
		"brand": "Jeep", "model": "Compass", "color": "Preto", "plate": "SUV-0001", "type": "suv",
	}, http.StatusCreated))
	e.cars = []any{e.vehicleID, suv["id"]}
	return e
}

func (e *detailEnv) request(t *testing.T, fields map[string]any) map[string]any {
	t.Helper()
	body := map[string]any{
		"shopId": e.shopID, "items": []map[string]any{{"vehicleId": e.cars[0], "addOnIds": []string{"add-motor"}}, {"vehicleId": e.cars[1]}},
		"addressId": e.address, "pickupAt": detailPickup(e.pickups),
		"paymentMethod": "pix", "services": []string{"Polimento técnico", "Vitrificação de pintura"}, "notes": "Risco na porta traseira",
	}
	e.pickups++
	for k, v := range fields {
		body[k] = v
	}
	return dataObject(t, do(t, e.h, http.MethodPost, "/api/v1/orders/detail", e.customer, body, http.StatusCreated))
}

// quote prices the cars at 425 and 170 reais for the Washer.
func (e *detailEnv) quote(t *testing.T, id string, want int) map[string]any {
	t.Helper()
	order := dataObject(t, do(t, e.h, http.MethodGet, "/api/v1/orders/"+id, e.washer, nil, http.StatusOK))
	items := order["items"].([]any)
	resp := do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/quote", e.washer, map[string]any{
		"notes": "Polimento técnico e vitrificação", "days": 2,
		"items": []map[string]any{
			{"itemId": items[0].(map[string]any)["id"], "amountCents": 42500},
			{"itemId": items[1].(map[string]any)["id"], "amountCents": 17000},
		},
	}, want)
	if want != http.StatusOK {
		return nil
	}
	return dataObject(t, resp)
}

func TestDetailOrderQuotePayPickupReturnAndPayout(t *testing.T) {
	e := newDetailEnv(t)
	order := e.request(t, map[string]any{"couponCode": "BEMVINDO10"})
	id := order["id"].(string)
	if order["status"] != "quoteRequested" || order["kind"] != "detail" || order["totalCents"].(float64) != 0 || order["shop"] == nil {
		t.Fatalf("unexpected new detail order: %#v", order)
	}
	if picked := order["detailServices"].([]any); len(picked) != 2 || picked[0] != "Polimento técnico" {
		t.Fatalf("the options picked go with the order: %#v", order["detailServices"])
	}
	if addOns := order["items"].([]any)[0].(map[string]any)["addOns"].([]any); len(addOns) != 1 || addOns[0].(map[string]any)["price"].(float64) != 0 {
		t.Fatalf("the add-on goes to the shop to quote, at no price of its own: %#v", order["items"])
	}
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/payment-intent", e.customer, map[string]any{}, http.StatusConflict)
	if washerView := dataObject(t, do(t, e.h, http.MethodGet, "/api/v1/orders/"+id, e.washer, nil, http.StatusOK)); washerView["hasCoupon"] != true {
		t.Fatalf("the Washer should know a coupon lowers their share: %#v", washerView)
	}

	// The Washer types what they receive; the customer pays it plus 15%, minus 10%.
	quoted := e.quote(t, id, http.StatusOK)
	if quoted["status"] != "quoted" || quoted["earningsCents"].(float64) != 53550 || quoted["totalCents"].(float64) != 0 {
		t.Fatalf("the Washer should see only their share (63000 - 15%%): %#v", quoted)
	}
	order = e.get(t, id)
	if order["priceCents"].(float64) != 70000 || order["discountCents"].(float64) != 7000 || order["totalCents"].(float64) != 63000 || order["quoteDays"].(float64) != 2 {
		t.Fatalf("unexpected quote for the customer: %#v", order)
	}
	e.quote(t, id, http.StatusConflict) // only once

	// Approving is paying.
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/payment-intent", e.customer, map[string]any{}, http.StatusCreated)
	if amount := e.stripe.amounts["pi_1"]; amount != "63000" {
		t.Fatalf("charged %s, want 63000", amount)
	}
	e.stripe.succeed()
	do(t, e.h, http.MethodGet, "/api/v1/orders/"+id+"/payment", e.customer, nil, http.StatusOK) // syncs the intent
	if order = e.get(t, id); order["status"] != "accepted" || order["respondBy"] != nil {
		t.Fatalf("a paid quote should approve the order: %#v", order)
	}

	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/return", e.customer, nil, http.StatusConflict) // not picked up yet
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/advance", e.washer, nil, http.StatusOK)        // pickingUp
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/cancel", e.customer, nil, http.StatusConflict)
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/cancel", e.washer, nil, http.StatusConflict)
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/advance", e.washer, nil, http.StatusOK) // atShop

	// The customer takes the car back: no refund, the shop is paid as usual.
	order = dataObject(t, do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/return", e.customer, nil, http.StatusOK))
	if order["status"] != "delivering" || order["returnRequestedAt"] == nil || order["completionCode"] == nil {
		t.Fatalf("the car should be on its way back with the code shown: %#v", order)
	}
	completeWithCode(t, e.h, id, e.customer, e.washer)
	if e.stripe.refunds.Load() != 0 {
		t.Fatal("taking the car back must not refund")
	}
	wallet := dataObject(t, do(t, e.h, http.MethodGet, "/api/v1/provider/wallet", e.washer, nil, http.StatusOK))
	if wallet["pendingCents"].(float64) != 53550 {
		t.Fatalf("the shop should get its share: %#v", wallet["pendingCents"])
	}
}

func TestDetailQuoteDeadlines(t *testing.T) {
	e := newDetailEnv(t)
	jobs := func(after time.Duration) { e.jobs.ExpireOverdue(context.Background(), time.Now().Add(after)) }

	// The shop has 10 minutes to quote.
	late := e.request(t, nil)["id"].(string)
	jobs(services.ShopReplyWindow - time.Minute)
	if e.get(t, late)["status"] != "quoteRequested" {
		t.Fatal("expired too early")
	}
	jobs(services.ShopReplyWindow + time.Minute)
	if order := e.get(t, late); order["status"] != "expired" || !strings.Contains(order["cancellationReason"].(string), "loja") {
		t.Fatalf("an unanswered request should expire: %#v", order)
	}
	e.quote(t, late, http.StatusConflict)

	// The quote is valid for 30 minutes; an open payment is cancelled with it.
	lapsed := e.request(t, nil)["id"].(string)
	e.quote(t, lapsed, http.StatusOK)
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+lapsed+"/payment-intent", e.customer, map[string]any{}, http.StatusCreated)
	jobs(services.QuoteWindow + time.Minute)
	if order := e.get(t, lapsed); order["status"] != "expired" {
		t.Fatalf("an unpaid quote should lapse: %#v", order)
	}
	if e.stripe.cancels.Load() != 1 {
		t.Fatalf("the open payment should be cancelled, got %d cancels", e.stripe.cancels.Load())
	}
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+lapsed+"/payment-intent", e.customer, map[string]any{}, http.StatusConflict)

	// The shop may decline; the customer may cancel a quoted order for free.
	declined := e.request(t, nil)["id"].(string)
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+declined+"/decline", e.washer, map[string]any{"reason": "Agenda cheia"}, http.StatusOK)
	if order := e.get(t, declined); order["status"] != "cancelled" || !strings.Contains(order["cancellationReason"].(string), "Agenda cheia") {
		t.Fatalf("unexpected declined order: %#v", order)
	}
	cancelled := e.request(t, nil)["id"].(string)
	e.quote(t, cancelled, http.StatusOK)
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+cancelled+"/cancel", e.customer, nil, http.StatusOK)

	// A detail order never shows up for other Washers, and needs the quote first.
	if availableIDs(t, e.h, e.washer)[cancelled] {
		t.Fatal("detail orders are not open to every Washer")
	}
	pending := e.request(t, nil)["id"].(string)
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+pending+"/advance", e.washer, nil, http.StatusConflict)
	do(t, e.h, http.MethodPatch, "/api/v1/orders/"+pending+"/status", e.washer, map[string]any{"status": "pickingUp"}, http.StatusConflict)
}

// shopsAt lists the brand names of the shops free at a pickup time.
func (e *detailEnv) shopsAt(t *testing.T, at string) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	for _, s := range dataArray(t, do(t, e.h, http.MethodGet, "/api/v1/detail-shops?timeZone=America/Sao_Paulo&pickupAt="+url.QueryEscape(at), e.customer, nil, http.StatusOK)) {
		names[s.(map[string]any)["brandName"].(string)] = true
	}
	return names
}

func TestDemoShopsLeaveSaturdayAfternoonWithoutShops(t *testing.T) {
	e := newDetailEnv(t)
	loc, _ := time.LoadLocation("America/Sao_Paulo")
	saturday := time.Now().In(loc).AddDate(0, 0, 1)
	for saturday.Weekday() != time.Saturday {
		saturday = saturday.AddDate(0, 0, 1)
	}
	at := func(hour int) string {
		return time.Date(saturday.Year(), saturday.Month(), saturday.Day(), hour, 0, 0, 0, loc).Format(time.RFC3339)
	}
	if weekday := e.shopsAt(t, detailPickup(0)); !weekday["Costa Detail"] || weekday["Brilho Express"] {
		t.Fatalf("weekdays: only Costa Detail, got %v", weekday)
	}
	if morning := e.shopsAt(t, at(10)); len(morning) != 1 || !morning["Brilho Express"] {
		t.Fatalf("Saturday morning: only Brilho Express, got %v", morning)
	}
	if afternoon := e.shopsAt(t, at(14)); len(afternoon) != 0 {
		t.Fatalf("Saturday afternoon: no shop, got %v", afternoon)
	}
}

func TestDetailShopsFollowShopHoursAndAgenda(t *testing.T) {
	e := newDetailEnv(t)
	listed := func(at string) bool { return e.shopsAt(t, at)["Costa Detail"] }
	at := detailPickup(5)
	night := strings.Replace(at, "T10:00", "T20:00", 1)
	if !listed(at) || listed(night) {
		t.Fatal("the shop is listed only inside its hours (08:00 to 18:00)")
	}
	body := func(pickup string) map[string]any {
		return map[string]any{"shopId": e.shopID, "items": []map[string]any{{"vehicleId": e.cars[0]}}, "addressId": e.address,
			"pickupAt": pickup, "timeZone": "America/Sao_Paulo", "paymentMethod": "pix", "services": []string{"Polimento técnico"}}
	}
	notOffered := body(at)
	notOffered["services"] = []string{"Pintura"}
	do(t, e.h, http.MethodPost, "/api/v1/orders/detail", e.customer, notOffered, http.StatusUnprocessableEntity)
	do(t, e.h, http.MethodPost, "/api/v1/orders/detail", e.customer, body(night), http.StatusUnprocessableEntity)

	// The approved shop changes its own settings: open at night, not in the morning.
	settings := func(opens, closes string, drivers int, services []string, want int) {
		do(t, e.h, http.MethodPut, "/api/v1/provider/detail-shop/settings", e.washer, map[string]any{
			"openDays": "123456", "opensAt": opens, "closesAt": closes, "drivers": drivers, "services": services}, want)
	}
	options := []string{"Polimento técnico"}
	settings("18:00", "08:00", 1, options, http.StatusUnprocessableEntity)
	settings("08:00", "18:00", 1, []string{"Polimento", "polimento"}, http.StatusUnprocessableEntity)
	settings("08:00", "18:00", 1, []string{}, http.StatusUnprocessableEntity)
	do(t, e.h, http.MethodPut, "/api/v1/provider/detail-shop/settings", e.customer, map[string]any{
		"openDays": "1", "opensAt": "08:00", "closesAt": "18:00", "drivers": 1, "services": options}, http.StatusForbidden)
	settings("14:00", "22:00", 1, options, http.StatusOK)
	if listed(at) || !listed(night) {
		t.Fatal("the shop is listed in its new hours only")
	}
	settings("08:00", "18:00", 1, options, http.StatusOK)

	do(t, e.h, http.MethodPost, "/api/v1/orders/detail", e.customer, body(at), http.StatusCreated)
	if listed(strings.Replace(at, "T10:00", "T11:00", 1)) || !listed(strings.Replace(at, "T10:00", "T13:00", 1)) {
		t.Fatal("a shop with a pickup at 10:00 is busy until 12:00")
	}
	do(t, e.h, http.MethodPost, "/api/v1/orders/detail", e.customer, body(strings.Replace(at, "T10:00", "T11:00", 1)), http.StatusConflict)

	// With 2 drivers the shop takes a second pickup near the first, not a third.
	settings("08:00", "18:00", 2, options, http.StatusOK)
	eleven := strings.Replace(at, "T10:00", "T11:00", 1)
	if !listed(eleven) {
		t.Fatal("a shop with 2 drivers and 1 pickup is still free")
	}
	do(t, e.h, http.MethodPost, "/api/v1/orders/detail", e.customer, body(eleven), http.StatusCreated)
	if listed(eleven) {
		t.Fatal("both drivers are busy")
	}
}

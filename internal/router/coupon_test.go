package router_test

import (
	"net/http"
	"testing"
)

func TestCouponRulesAndAdmin(t *testing.T) {
	handler, _ := newTestServer(t)
	customer := accessToken(t, login(t, handler, "demo@washhome.com", "123456"))
	admin := accessToken(t, login(t, handler, "admin@washhome.com", "123456"))

	vehicleID := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/vehicles", customer, nil, http.StatusOK))[0].(map[string]any)["id"]
	addressID := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/addresses", customer, nil, http.StatusOK))[0].(map[string]any)["id"]
	order := func(code string, want int) map[string]any {
		return do(t, handler, http.MethodPost, "/api/v1/orders", customer, map[string]any{
			"vehicleId": vehicleID, "addressId": addressID, "serviceId": "srv-completa",
			"scheduledAt": nextValidSchedule(), "paymentMethod": "pix", "couponCode": code,
		}, want)
	}

	// Admin only; code normalized; duplicates and bad percent refused.
	do(t, handler, http.MethodPost, "/api/v1/admin/coupons", customer, map[string]any{"code": "X", "percent": 5}, http.StatusForbidden)
	do(t, handler, http.MethodPost, "/api/v1/admin/coupons", admin, map[string]any{"code": "zero", "percent": 0}, http.StatusUnprocessableEntity)
	created := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/admin/coupons", admin, map[string]any{"code": " verao20 ", "percent": 20, "maxUses": 1}, http.StatusOK))
	if created["code"] != "VERAO20" || created["active"] != true {
		t.Fatalf("unexpected coupon: %#v", created)
	}
	do(t, handler, http.MethodPost, "/api/v1/admin/coupons", admin, map[string]any{"code": "VERAO20", "percent": 10}, http.StatusConflict)

	// One use per customer.
	order("BEMVINDO10", http.StatusCreated)
	order("bemvindo10", http.StatusUnprocessableEntity)

	// Switched off: refused; back on and used once: exhausted (maxUses 1).
	id := created["id"].(string)
	do(t, handler, http.MethodPatch, "/api/v1/admin/coupons/"+id, admin, map[string]any{"active": false}, http.StatusOK)
	order("VERAO20", http.StatusUnprocessableEntity)
	do(t, handler, http.MethodPatch, "/api/v1/admin/coupons/"+id, admin, map[string]any{"active": true}, http.StatusOK)
	order("VERAO20", http.StatusCreated)
	list := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/admin/coupons", admin, nil, http.StatusOK))
	if list[0].(map[string]any)["usedCount"].(float64) != 1 {
		t.Fatalf("usedCount should be 1: %#v", list[0])
	}
}

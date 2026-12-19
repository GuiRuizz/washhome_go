package router_test

import (
	"net/http"
	"testing"
)

func TestWasherGoalsAndHiddenFee(t *testing.T) {
	handler, _ := newTestServer(t)
	customer := accessToken(t, login(t, handler, "demo@washhome.com", "123456"))
	provider := accessToken(t, login(t, handler, "provider@washhome.com", "123456"))
	admin := accessToken(t, login(t, handler, "admin@washhome.com", "123456"))

	// Admin only; bad input refused; levels numbered by target.
	goal := map[string]any{"title": "Primeiras lavagens", "metric": "washes", "period": "lifetime",
		"levels": []map[string]any{{"target": 2, "bonusCents": 1000}, {"target": 1, "bonusCents": 500}}}
	do(t, handler, http.MethodPost, "/api/v1/admin/goals", provider, goal, http.StatusForbidden)
	do(t, handler, http.MethodPost, "/api/v1/admin/goals", admin, map[string]any{"title": "X", "metric": "rating", "period": "weekly",
		"levels": []map[string]any{{"target": 1, "bonusCents": 1}}}, http.StatusUnprocessableEntity)
	created := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/admin/goals", admin, goal, http.StatusOK))
	if lv := created["levels"].([]any)[0].(map[string]any); lv["level"].(float64) != 1 || lv["target"].(float64) != 1 {
		t.Fatalf("levels should be sorted by target: %#v", created["levels"])
	}

	// One order through completion.
	vehicleID := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/vehicles", customer, nil, http.StatusOK))[0].(map[string]any)["id"]
	addressID := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/addresses", customer, nil, http.StatusOK))[0].(map[string]any)["id"]
	orderID := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/orders", customer, map[string]any{
		"vehicleId": vehicleID, "addressId": addressID, "serviceId": "srv-completa",
		"scheduledAt": nextValidSchedule(), "paymentMethod": "pix",
	}, http.StatusCreated))["id"].(string)

	// The Washer sees his share, never the customer's price or the payment.
	accepted := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/accept", provider, nil, http.StatusOK))
	if accepted["totalCents"].(float64) != 0 || accepted["earningsCents"] == nil || accepted["earningsCents"].(float64) <= 0 {
		t.Fatalf("washer should get earnings instead of total: total=%v earnings=%v", accepted["totalCents"], accepted["earningsCents"])
	}
	do(t, handler, http.MethodGet, "/api/v1/orders/"+orderID+"/payment", provider, nil, http.StatusForbidden)
	if earnings := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/provider/earnings", provider, nil, http.StatusOK)); earnings["totalPlatformFee"] != nil {
		t.Fatalf("earnings must not show the platform fee: %#v", earnings)
	}

	for range 3 { // onTheWay, arrived, washing
		do(t, handler, http.MethodPost, "/api/v1/orders/"+orderID+"/advance", provider, nil, http.StatusOK)
	}
	completeWithCode(t, handler, orderID, customer, provider)

	// Level 1 reached and paid once; level 2 still open.
	goals := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/provider/goals", provider, nil, http.StatusOK))
	last, _ := goals["lastAchievement"].(map[string]any)
	if last == nil || last["level"].(float64) != 1 || last["bonusCents"].(float64) != 500 {
		t.Fatalf("expected level 1 as last achievement: %#v", goals["lastAchievement"])
	}
	var g map[string]any
	for _, x := range goals["goals"].([]any) {
		if x.(map[string]any)["id"] == created["id"] {
			g = x.(map[string]any)
		}
	}
	levels := g["levels"].([]any)
	if g["progress"].(float64) != 1 || levels[0].(map[string]any)["achieved"] != true || levels[1].(map[string]any)["achieved"] != false {
		t.Fatalf("unexpected progress: %#v", g)
	}

	var bonuses int
	for _, e := range dataObject(t, do(t, handler, http.MethodGet, "/api/v1/provider/wallet", provider, nil, http.StatusOK))["entries"].([]any) {
		if e.(map[string]any)["kind"] == "goal_bonus" {
			bonuses++
		}
	}
	if bonuses != 1 {
		t.Fatalf("expected one goal bonus in the wallet, got %d", bonuses)
	}
}

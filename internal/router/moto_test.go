package router_test

import (
	"net/http"
	"testing"
)

func TestMotoPriceAndCarOnlyCatalog(t *testing.T) {
	handler, _ := newTestServer(t)
	token := accessToken(t, login(t, handler, "demo@washhome.com", "123456"))
	addressID := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/addresses", token, nil, http.StatusOK))[0].(map[string]any)["id"].(string)

	catalog := dataObject(t, do(t, handler, http.MethodGet, "/api/v1/catalog", "", nil, http.StatusOK))
	if got := catalog["vehicleMultipliers"].(map[string]any)["moto"]; got != 0.6 {
		t.Fatalf("moto multiplier = %v", got)
	}
	carOnly := map[string]bool{}
	for _, list := range []string{"services", "addOns"} {
		for _, entry := range catalog[list].([]any) {
			e := entry.(map[string]any)
			carOnly[e["id"].(string)] = e["carOnly"].(bool)
		}
	}
	if !carOnly["srv-completa"] || !carOnly["add-ar"] || carOnly["srv-simples"] || carOnly["add-motor"] {
		t.Fatalf("unexpected carOnly flags: %v", carOnly)
	}

	moto := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/vehicles", token, map[string]any{
		"brand": "Honda", "model": "CG 160", "color": "Vermelha", "plate": "MOT-0A01", "type": "moto",
	}, http.StatusCreated))
	order := func(serviceID string, addOns []string, want int) map[string]any {
		return do(t, handler, http.MethodPost, "/api/v1/orders", token, map[string]any{
			"vehicleId": moto["id"], "addressId": addressID, "serviceId": serviceID, "addOnIds": addOns,
			"scheduledAt": nextValidSchedule(), "paymentMethod": "pix",
		}, want)
	}
	order("srv-completa", nil, http.StatusUnprocessableEntity)
	order("srv-simples", []string{"add-bancos"}, http.StatusUnprocessableEntity)
	// 4000 x 0.6 + 4000 (engine).
	if got := dataObject(t, order("srv-simples", []string{"add-motor"}, http.StatusCreated))["priceCents"]; got != 6400.0 {
		t.Fatalf("moto price = %v", got)
	}
}

func TestTutorialDoneIsSavedOnTheAccount(t *testing.T) {
	handler, _ := newTestServer(t)
	token := accessToken(t, login(t, handler, "demo@washhome.com", "123456"))
	if dataObject(t, do(t, handler, http.MethodGet, "/api/v1/users/me", token, nil, http.StatusOK))["tutorialDone"] != false {
		t.Fatal("new account should not have seen the tutorial")
	}
	do(t, handler, http.MethodPatch, "/api/v1/users/me", token, map[string]any{"tutorialDone": true}, http.StatusOK)
	if dataObject(t, do(t, handler, http.MethodGet, "/api/v1/users/me", token, nil, http.StatusOK))["tutorialDone"] != true {
		t.Fatal("tutorialDone was not saved")
	}
	if got := len(dataArray(t, do(t, handler, http.MethodGet, "/api/v1/tutorials", token, nil, http.StatusOK))); got != 5 {
		t.Fatalf("customer tutorials = %d", got)
	}
	// Becoming a Washer shows the Washer tips again.
	do(t, handler, http.MethodPost, "/api/v1/users/me/become-provider", token, map[string]any{}, http.StatusOK)
	if dataObject(t, do(t, handler, http.MethodGet, "/api/v1/users/me", token, nil, http.StatusOK))["tutorialDone"] != false {
		t.Fatal("tutorialDone should reset for a new Washer")
	}
	washer := accessToken(t, login(t, handler, "demo@washhome.com", "123456")) // new token carries the new role
	first := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/tutorials", washer, nil, http.StatusOK))[0].(map[string]any)
	if first["id"] != "availability" {
		t.Fatalf("washer tutorials should start with availability, got %v", first["id"])
	}
}

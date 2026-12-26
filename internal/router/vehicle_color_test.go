package router_test

import (
	"net/http"
	"testing"
)

func TestVehicleColorHex(t *testing.T) {
	handler, _ := newTestServer(t)
	token := accessToken(t, login(t, handler, "demo@washhome.com", "123456"))
	body := map[string]any{"brand": "Fiat", "model": "Uno", "color": "Azul Tiffany", "colorHex": "#0abab5", "plate": "COR-1A23", "type": "hatch"}
	if got := dataObject(t, do(t, handler, http.MethodPost, "/api/v1/vehicles", token, body, http.StatusCreated))["colorHex"]; got != "#0abab5" {
		t.Fatalf("colorHex = %v", got)
	}
	body["colorHex"] = "azul"
	do(t, handler, http.MethodPost, "/api/v1/vehicles", token, body, http.StatusUnprocessableEntity)
}

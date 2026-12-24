package router_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// status sends a request as the given platform ("" sends no header) and
// returns the HTTP status.
func status(t *testing.T, h http.Handler, method, path, platform, body string) int {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if platform != "" {
		req.Header.Set("X-Client-Platform", platform)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func features(t *testing.T, h http.Handler, platform string) map[string]bool {
	t.Helper()
	data := dataObject(t, do(t, h, http.MethodGet, "/api/v1/features?platform="+platform, "", nil, http.StatusOK))
	raw, _ := json.Marshal(data)
	var out map[string]bool
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode features: %v", err)
	}
	return out
}

func TestFeatureFlagsPerPlatform(t *testing.T) {
	handler, _ := newTestServer(t)

	if got := features(t, handler, "web"); !got["store"] || !got["service_3d"] || !got["detail"] || len(got) != 10 {
		t.Fatalf("every feature should start on: %#v", got)
	}
	do(t, handler, http.MethodGet, "/api/v1/features", "", nil, http.StatusBadRequest)

	customer := accessToken(t, login(t, handler, "demo@washhome.com", "123456"))
	admin := accessToken(t, login(t, handler, "admin@washhome.com", "123456"))

	// Only admins see and change the flags.
	do(t, handler, http.MethodGet, "/api/v1/admin/features", customer, nil, http.StatusForbidden)
	do(t, handler, http.MethodPatch, "/api/v1/admin/features/store", customer, map[string]any{"app": false}, http.StatusForbidden)
	do(t, handler, http.MethodPatch, "/api/v1/admin/features/nope", admin, map[string]any{"app": false}, http.StatusNotFound)
	do(t, handler, http.MethodPatch, "/api/v1/admin/features/store", admin, map[string]any{}, http.StatusUnprocessableEntity)

	// Store off in the app only.
	updated := dataObject(t, do(t, handler, http.MethodPatch, "/api/v1/admin/features/store", admin, map[string]any{"app": false}, http.StatusOK))
	if updated["web"] != true || updated["app"] != false || updated["name"] != "Loja" {
		t.Fatalf("unexpected update result: %#v", updated)
	}
	if features(t, handler, "app")["store"] || !features(t, handler, "web")["store"] {
		t.Fatal("store should be off in the app and on in the web")
	}
	if got := status(t, handler, http.MethodGet, "/api/v1/store/categories", "app", ""); got != http.StatusForbidden {
		t.Fatalf("app store request: status %d, want 403", got)
	}
	if got := status(t, handler, http.MethodGet, "/api/v1/store/categories", "web", ""); got != http.StatusOK {
		t.Fatalf("web store request: status %d, want 200", got)
	}
	// A client that does not say which it is gets the feature while any
	// platform has it.
	if got := status(t, handler, http.MethodGet, "/api/v1/store/categories", "", ""); got != http.StatusOK {
		t.Fatalf("store request without platform: status %d, want 200", got)
	}

	// Off everywhere.
	do(t, handler, http.MethodPatch, "/api/v1/admin/features/store", admin, map[string]any{"web": false}, http.StatusOK)
	if got := status(t, handler, http.MethodGet, "/api/v1/store/categories", "", ""); got != http.StatusForbidden {
		t.Fatalf("store request with store off: status %d, want 403", got)
	}

	// The admin list keeps the catalog order and the saved values.
	list := dataArray(t, do(t, handler, http.MethodGet, "/api/v1/admin/features", admin, nil, http.StatusOK))
	if len(list) != 10 {
		t.Fatalf("admin list has %d features, want 10", len(list))
	}
	store := list[1].(map[string]any)
	if store["key"] != "store" || store["web"] != false || store["app"] != false {
		t.Fatalf("unexpected store flag: %#v", store)
	}

	// Password reset off in the web: the route answers 403 before the body
	// is read.
	do(t, handler, http.MethodPatch, "/api/v1/admin/features/password_reset", admin, map[string]any{"web": false}, http.StatusOK)
	body := `{"email":"demo@washhome.com"}`
	if got := status(t, handler, http.MethodPost, "/api/v1/auth/forgot-password", "web", body); got != http.StatusForbidden {
		t.Fatalf("forgot-password from web: status %d, want 403", got)
	}

	// Coupons off: validating and booking with a coupon are refused.
	do(t, handler, http.MethodPatch, "/api/v1/admin/features/coupons", admin, map[string]any{"web": false, "app": false}, http.StatusOK)
	if got := status(t, handler, http.MethodPost, "/api/v1/catalog/coupons/validate", "app", `{"code":"BEMVINDO10"}`); got != http.StatusForbidden {
		t.Fatalf("coupon validation: status %d, want 403", got)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/orders", strings.NewReader(`{"addressId":"x","paymentMethod":"pix","couponCode":"BEMVINDO10"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+customer)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "feature_disabled") {
		t.Fatalf("order with coupon: status %d body %s, want 403 feature_disabled", rec.Code, rec.Body.String())
	}
}

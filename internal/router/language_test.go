package router_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnswersInTheLanguageOfTheRequest(t *testing.T) {
	h, _ := newTestServer(t)
	admin := accessToken(t, login(t, h, "admin@washhome.com", "123456"))
	get := func(path, token, lang string) string {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Language", lang)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	for _, c := range []struct{ path, token, lang, want string }{
		{"/api/v1/catalog", "", "", "Lavagem Completa"},
		{"/api/v1/catalog", "", "en-US,en;q=0.9", "Full Wash"},
		{"/api/v1/store/categories", "", "en", "Safety gear"},
		{"/api/v1/nope", "", "en", `"code":"route_not_found","message":"route not found"`},
		{"/api/v1/users/me", "", "en", "missing access token"},
		{"/api/v1/admin/features", admin, "en", "Wash booking"},
		// The panels edit these texts, so they get the stored ones.
		{"/api/v1/admin/store/categories", admin, "en", "Produtos de limpeza"},
		{"/api/v1/admin/goals", admin, "en", "Lavagens da semana"},
	} {
		if got := get(c.path, c.token, c.lang); !strings.Contains(got, c.want) {
			t.Errorf("%s (%q): no %q in %.300s", c.path, c.lang, c.want, got)
		}
	}
}

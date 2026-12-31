package router_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearchesAddressesAbroad(t *testing.T) {
	part := func(text string, types ...string) map[string]any {
		return map[string]any{"longText": text, "types": types}
	}
	places := map[string][]map[string]any{
		"us":  {part("1234", "street_number"), part("Ocean Drive", "route"), part("Miami Beach", "locality", "political"), part("Florida", "administrative_area_level_1"), part("33139", "postal_code")},
		"zip": {part("33139", "postal_code"), part("Miami Beach", "locality"), part("Florida", "administrative_area_level_1")},
		"uk":  {part("10", "street_number"), part("Downing Street", "route"), part("London", "postal_town"), part("England", "administrative_area_level_1"), part("SW1A 2AA", "postal_code")},
		"ny":  {part("200", "street_number"), part("Eastern Parkway", "route"), part("Brooklyn", "sublocality_level_1", "sublocality"), part("Kings County", "administrative_area_level_2"), part("New York", "administrative_area_level_1"), part("11238", "postal_code")},
		"kr":  {part("110", "premise"), part("Sejong-daero", "sublocality_level_4", "sublocality"), part("Jung District", "sublocality_level_1", "sublocality"), part("Seoul", "administrative_area_level_1"), part("04524", "postal_code")},
		"jp":  {part("Some Building", "premise"), part("1", "premise"), part("21", "sublocality_level_4", "sublocality"), part("2-chome", "sublocality_level_3"), part("Dogenzaka", "sublocality_level_2"), part("Shibuya", "locality"), part("Tokyo", "administrative_area_level_1"), part("150-0043", "postal_code")},
	}
	var asked map[string]any
	fail := false
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail || r.Header.Get("X-Goog-Api-Key") != "test-key" || r.Header.Get("X-Goog-FieldMask") == "" {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost {
			_ = json.NewDecoder(r.Body).Decode(&asked)
			_, _ = w.Write([]byte(`{"suggestions":[{"placePrediction":{"placeId":"zip","text":{"text":"33139 Miami Beach"}}}]}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"location":          map[string]any{"latitude": 25.7, "longitude": -80.1},
			"addressComponents": places[strings.TrimPrefix(r.URL.Path, "/v1/places/")],
		})
	}))
	defer google.Close()

	h, cfg, db := newTestEnv(t)
	e := pricingEnv{t, h, db, accessToken(t, login(t, h, "admin@washhome.com", "123456")), accessToken(t, login(t, h, "demo@washhome.com", "123456"))}
	get := func(path string, want int) map[string]any {
		t.Helper()
		return do(t, e.h, http.MethodGet, "/api/v1/places"+path, e.customer, nil, want)
	}
	// The app sends 32 hexadecimal digits, the site a UUID.
	search := "?country=US&kind=postal_code&q=33139&session=0123456789abcdef0123456789abcdef"

	get(search, http.StatusUnprocessableEntity) // not on sale yet
	e.activate("US")
	if got := get(search, http.StatusOK)["data"].([]any); len(got) != 0 {
		t.Fatalf("no key must mean no suggestions, got %v", got)
	}

	cfg.GoogleMapsAPIKey, cfg.GooglePlacesURL = "test-key", google.URL

	found := get(search, http.StatusOK)["data"].([]any)
	if len(found) != 1 || found[0].(map[string]any)["id"] != "zip" {
		t.Fatalf("suggestions = %v", found)
	}
	if region := asked["includedRegionCodes"].([]any)[0]; region != "us" {
		t.Fatalf("region = %v", region)
	}
	for id, want := range map[string][5]string{
		"us":  {"Ocean Drive", "1234", "Miami Beach", "Florida", "33139"},
		"zip": {"", "", "Miami Beach", "Florida", "33139"},
		"uk":  {"Downing Street", "10", "London", "England", "SW1A 2AA"},
		"ny":  {"Eastern Parkway", "200", "Brooklyn", "New York", "11238"},
		"kr":  {"Sejong-daero", "110", "Seoul", "Seoul", "04524"},
		"jp":  {"Dogenzaka 2-chome 21", "1", "Shibuya", "Tokyo", "150-0043"},
	} {
		p := dataObject(t, get("/"+id, http.StatusOK))
		if got := [5]string{p["street"].(string), p["number"].(string), p["city"].(string), p["state"].(string), p["zip"].(string)}; got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
		if p["lat"].(float64) != 25.7 {
			t.Errorf("%s has no position", id)
		}
	}

	get("/a%20b", http.StatusNotFound)
	get("?country=US&kind=postal_code&q=3", http.StatusUnprocessableEntity)
	do(t, e.h, http.MethodGet, "/api/v1/places"+search, "", nil, http.StatusUnauthorized)
	fail = true
	get(search, http.StatusBadGateway)
}

package services

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
)

var placeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,300}$`)

// What each field of the form looks for in Google's autocomplete.
var placeTypes = map[string][]string{
	"postal_code": {"postal_code"},
	"address":     {"street_address", "premise", "subpremise", "route"},
}

// SuggestPlaces lists addresses of a country while the customer types. Without
// a Google key there are no suggestions, and the address is typed by hand.
//
// Google's terms only let us keep an address the person picked from its
// autocomplete, so there is no direct postal code lookup outside Brazil.
func (s *AddressService) SuggestPlaces(ctx context.Context, req dto.PlaceSuggestRequest, lang string) ([]dto.PlaceSuggestion, error) {
	country, err := activeCountry(ctx, s.db, req.Country)
	if err != nil {
		return nil, err
	}
	out := []dto.PlaceSuggestion{}
	if s.cfg.GoogleMapsAPIKey == "" {
		return out, nil
	}
	// Google takes the internet domain of the country, which differs only here.
	region := strings.ToLower(country.Code)
	if region == "gb" {
		region = "uk"
	}
	body, err := json.Marshal(map[string]any{
		"input":                req.Query,
		"includedRegionCodes":  []string{region},
		"includedPrimaryTypes": placeTypes[req.Kind],
		"languageCode":         lang,
		"sessionToken":         req.Session,
	})
	if err != nil {
		return nil, httpx.Internal(err)
	}
	var found struct {
		Suggestions []struct {
			PlacePrediction struct {
				PlaceID string `json:"placeId"`
				Text    struct {
					Text string `json:"text"`
				} `json:"text"`
			} `json:"placePrediction"`
		} `json:"suggestions"`
	}
	if err := s.google(ctx, http.MethodPost, "/v1/places:autocomplete",
		"suggestions.placePrediction.placeId,suggestions.placePrediction.text.text", body, &found); err != nil {
		return nil, err
	}
	for _, f := range found.Suggestions {
		out = append(out, dto.PlaceSuggestion{ID: f.PlacePrediction.PlaceID, Text: f.PlacePrediction.Text.Text})
	}
	return out, nil
}

// Place is the suggestion the customer picked, split into the form's fields.
func (s *AddressService) Place(ctx context.Context, id, session, lang string) (*dto.Place, error) {
	if s.cfg.GoogleMapsAPIKey == "" || !placeID.MatchString(id) {
		return nil, httpx.NotFound("endereço não encontrado")
	}
	var found struct {
		Location struct {
			Lat float64 `json:"latitude"`
			Lng float64 `json:"longitude"`
		} `json:"location"`
		Components []placeComponent `json:"addressComponents"`
	}
	query := url.Values{"languageCode": {lang}}
	if session != "" {
		query.Set("sessionToken", session)
	}
	if err := s.google(ctx, http.MethodGet, "/v1/places/"+id+"?"+query.Encode(), "addressComponents,location", nil, &found); err != nil {
		return nil, err
	}
	place := splitAddress(found.Components)
	place.Lat, place.Lng = found.Location.Lat, found.Location.Lng
	return &place, nil
}

type placeComponent struct {
	Text  string   `json:"longText"`
	Types []string `json:"types"`
}

func splitAddress(components []placeComponent) dto.Place {
	parts := map[string]string{}
	for _, c := range components {
		for _, t := range c.Types {
			// Japan sends the name of the building before its number, both as premise.
			if parts[t] == "" || t == "premise" {
				parts[t] = c.Text
			}
		}
	}
	// New York's boroughs come without a locality, only with their county.
	borough := ""
	if parts["administrative_area_level_2"] != "" {
		borough = parts["sublocality_level_1"]
	}
	place := dto.Place{
		Street:   parts["route"],
		Number:   cmp.Or(parts["street_number"], parts["premise"]),
		District: cmp.Or(parts["sublocality_level_1"], parts["neighborhood"]),
		City:     cmp.Or(parts["locality"], parts["postal_town"], borough, parts["administrative_area_level_2"], parts["administrative_area_level_1"]),
		State:    cmp.Or(parts["administrative_area_level_1"], parts["administrative_area_level_2"]),
		Zip:      parts["postal_code"],
	}
	// Japan and Korea name areas and blocks instead of streets.
	if place.Street == "" {
		var levels []string
		for _, level := range []string{"sublocality_level_2", "sublocality_level_3", "sublocality_level_4"} {
			if parts[level] != "" {
				levels = append(levels, parts[level])
			}
		}
		place.Street = strings.Join(levels, " ")
	}
	return place
}

func (s *AddressService) google(ctx context.Context, method, path, fields string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, s.cfg.GooglePlacesURL+path, bytes.NewReader(body))
	if err != nil {
		return httpx.Internal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Goog-Api-Key", s.cfg.GoogleMapsAPIKey)
	req.Header.Set("X-Goog-FieldMask", fields)
	unavailable := func(err error) error {
		return httpx.Wrap(err, http.StatusBadGateway, "places_unavailable", "não foi possível buscar o endereço; preencha os campos")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return unavailable(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return unavailable(err)
	}
	if resp.StatusCode != http.StatusOK {
		// Google's answer says what is wrong with the key; it never contains the key.
		return unavailable(fmt.Errorf("google places: %s: %.300s", resp.Status, data))
	}
	if err := json.Unmarshal(data, out); err != nil {
		return unavailable(err)
	}
	return nil
}

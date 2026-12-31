package pricing

import (
	"testing"

	"github.com/washhome/api/internal/models"
)

func country(currency, rate, factor string, minimum, step int64) models.Country {
	r, _ := ParseRate(rate)
	f, _ := ParseRate(factor)
	return models.Country{Currency: currency, Rate: r, Factor: f, MinPrice: minimum, RoundTo: step}
}

func TestWash(t *testing.T) {
	usd, eur := country("USD", "0.20", "2", 0, 10), country("EUR", "0.17", "1.5", 0, 10)
	jpy, krw := country("JPY", "30", "1.3", 0, 100), country("KRW", "280", "1.4", 0, 1000)
	for _, c := range []struct {
		name    string
		country models.Country
		brl     int64
		want    int64
	}{
		{"R$ 100 in the USA", usd, 10000, 4000},
		{"R$ 100 in Portugal", eur, 10000, 2550},
		{"R$ 100 in Japan", jpy, 10000, 3900},
		{"R$ 100 in Korea (39,200)", krw, 10000, 39000},
		{"R$ 110 in the USA", usd, 11000, 4400},
		{"Brazil keeps the cents", country("BRL", "1", "1", 0, 1), 4637, 4637},
		{"half a step goes up", country("USD", "1", "1", 0, 10), 105, 110},
		{"below half goes down", country("USD", "1", "1", 0, 10), 104, 100},
		{"minimum", country("USD", "0.20", "2", 5000, 10), 10000, 5000},
		{"minimum not reached", country("USD", "0.20", "2", 3000, 10), 10000, 4000},
		{"rounding does not go below the minimum", country("JPY", "30", "1.3", 3920, 100), 10000, 4000},
		{"never free", krw, 1, 1000},
		{"three decimals", country("KWD", "0.06", "1", 0, 10), 10000, 6000},
	} {
		if got := Wash(c.country, c.brl); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	if got := AddOn(country("USD", "0.20", "2", 5000, 10), 4000); got != 1600 {
		t.Errorf("the minimum must not apply to add-ons: %d", got)
	}
}

func TestVehicleAndDiscount(t *testing.T) {
	for _, c := range []struct{ got, want int64 }{
		{ForVehicle(7000, 1.15), 8050}, {ForVehicle(4000, 0.6), 2400}, {ForVehicle(4030, 1.15), 4635}, // 4634.5
		{Discount(8050, 10, "BRL"), 805}, {Discount(3900, 10, "JPY"), 390}, {Discount(1005, 10, "USD"), 101},
		{Discount(6010, 10, "KWD"), 600}, // Stripe needs the last digit to be zero
	} {
		if c.got != c.want {
			t.Errorf("got %d, want %d", c.got, c.want)
		}
	}
}

func TestRates(t *testing.T) {
	for text, want := range map[string]string{"0.20": "0.2", "30": "30", "1.123456": "1.123456", "280.0": "280"} {
		scaled, err := ParseRate(text)
		if err != nil || FormatRate(scaled) != want {
			t.Errorf("%q: %q, %v", text, FormatRate(scaled), err)
		}
	}
	for _, text := range []string{"", "0", "0.0", "-1", "1e3", "1,5", "0.1234567", ".5", "abc", "12345678", "1.2.3"} {
		if _, err := ParseRate(text); err == nil {
			t.Errorf("%q must be refused", text)
		}
	}
}

func TestStripeAmount(t *testing.T) {
	for _, c := range []struct {
		currency    string
		minor, want int64
	}{{"BRL", 4000, 4000}, {"usd", 4000, 4000}, {"JPY", 3900, 3900}, {"KRW", 39000, 39000}, {"ISK", 5, 500}, {"MGA", 100000, 1000}} {
		if got := StripeAmount(c.minor, c.currency); got != c.want {
			t.Errorf("%s: got %d, want %d", c.currency, got, c.want)
		}
	}
	if places, ok := Decimals("XXX"); ok || places != 0 {
		t.Error("XXX is not a currency")
	}
}

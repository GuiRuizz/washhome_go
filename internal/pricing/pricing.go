// Package pricing is the only place that turns the base prices, in BRL cents,
// into what a customer pays in a country. Money is always an integer in the
// currency's minor unit (cents; whole yen for JPY).
package pricing

import (
	"errors"
	"math"
	"math/big"
	"strings"

	"github.com/washhome/api/internal/models"
)

// Scale is the fixed point of rates and factors: 1 is stored as 1000000.
const Scale = 1_000_000

// ForVehicle is a service's base price for a vehicle type, in BRL cents.
// The multiplier counts up to four decimal places.
func ForVehicle(baseCents int64, multiplier float64) int64 {
	return divRound(baseCents*int64(math.Round(multiplier*10_000)), 10_000)
}

// Wash is what one wash costs in the country: the larger of BRL price x rate x
// factor and the country's minimum, rounded to the country's step.
func Wash(c models.Country, brlCents int64) int64 { return convert(c, brlCents, c.MinPrice) }

// AddOn is what an add-on costs in the country. The minimum is for washes only.
func AddOn(c models.Country, brlCents int64) int64 { return convert(c, brlCents, 0) }

func convert(c models.Country, brlCents, minimum int64) int64 {
	if brlCents <= 0 {
		return 0
	}
	step := max(c.RoundTo, 1)
	places, ok := Decimals(c.Currency)
	if !ok {
		places = 2
	}
	// price = brlCents/100 x rate/Scale x factor/Scale x 10^places
	num := big.NewInt(brlCents)
	for _, f := range []int64{c.Rate, c.Factor, pow10(places)} {
		num.Mul(num, big.NewInt(f))
	}
	den := big.NewInt(100)
	for _, f := range []int64{Scale, Scale, step} {
		den.Mul(den, big.NewInt(f))
	}
	// Nearest step, half up: (2 num + den) / 2 den.
	num.Lsh(num, 1).Add(num, den)
	steps := num.Quo(num, den.Lsh(den, 1)).Int64()
	// Never below the minimum, and never free because of the rounding.
	return max(steps, (minimum+step-1)/step, 1) * step
}

// Discount is a percentage of a price, in amounts the currency can charge.
func Discount(minor int64, percent int, currency string) int64 {
	unit := ChargeUnit(currency)
	return divRound(minor*int64(percent), 100*unit) * unit
}

func divRound(n, d int64) int64 { return (2*n + d) / (2 * d) }

var errDecimal = errors.New("not a positive decimal with up to 6 places")

// ParseRate reads "0.20" exactly, without going through a float.
func ParseRate(text string) (int64, error) {
	whole, fraction, _ := strings.Cut(strings.TrimSpace(text), ".")
	if whole == "" || len(whole) > 7 || len(fraction) > 6 {
		return 0, errDecimal
	}
	var out int64
	for _, digit := range whole + fraction + strings.Repeat("0", 6-len(fraction)) {
		if digit < '0' || digit > '9' {
			return 0, errDecimal
		}
		out = out*10 + int64(digit-'0')
	}
	if out <= 0 {
		return 0, errDecimal
	}
	return out, nil
}

// FormatRate is the inverse of ParseRate: 200000 is "0.2".
func FormatRate(scaled int64) string {
	text := big.NewRat(scaled, Scale).FloatString(6)
	return strings.TrimSuffix(strings.TrimRight(text, "0"), ".")
}

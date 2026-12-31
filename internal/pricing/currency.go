package pricing

import "strings"

// ISO 4217 currencies in circulation, by number of decimal places.
var decimals = func() map[string]int {
	out := map[string]int{}
	for places, codes := range map[int]string{
		0: "BIF CLP DJF GNF ISK JPY KMF KRW PYG RWF UGX VND VUV XAF XOF XPF",
		2: "AED AFN ALL AMD AOA ARS AUD AWG AZN BAM BBD BDT BGN BMD BND BOB BRL BSD BTN BWP BYN BZD CAD CDF CHF CNY COP CRC CUP CVE CZK " +
			"DKK DOP DZD EGP ERN ETB EUR FJD FKP GBP GEL GHS GIP GMD GTQ GYD HKD HNL HTG HUF IDR ILS INR IRR JMD KES KGS KHR KPW KYD KZT " +
			"LAK LBP LKR LRD LSL MAD MDL MGA MKD MMK MNT MOP MRU MUR MVR MWK MXN MYR MZN NAD NGN NIO NOK NPR NZD PAB PEN PGK PHP PKR PLN " +
			"QAR RON RSD RUB SAR SBD SCR SDG SEK SGD SHP SLE SOS SRD SSP STN SVC SYP SZL THB TJS TMT TOP TRY TTD TWD TZS UAH USD UYU UZS " +
			"VED VES WST XCD YER ZAR ZMW ZWG",
		3: "BHD IQD JOD KWD LYD OMR TND",
	} {
		for _, code := range strings.Fields(codes) {
			out[code] = places
		}
	}
	return out
}()

// Decimals is how many decimal places a currency has; ok is false for a code
// that is not a currency.
func Decimals(currency string) (places int, ok bool) {
	places, ok = decimals[strings.ToUpper(currency)]
	return places, ok
}

// Major converts minor units (cents, or whole yen) to the number people read.
// Only for showing: sums and comparisons stay in minor units.
func Major(minor int64, currency string) float64 {
	places, ok := Decimals(currency)
	if !ok {
		places = 2
	}
	return float64(minor) / float64(pow10(places))
}

// ChargeUnit is the smallest step Stripe can charge, in minor units: it has no
// cents for MGA, and wants amounts with three decimals to end in zero.
func ChargeUnit(currency string) int64 {
	places, _ := Decimals(currency)
	switch {
	case strings.EqualFold(currency, "MGA"):
		return 100
	case places == 3:
		return 10
	default:
		return 1
	}
}

// StripeAmount converts minor units to the amount Stripe expects. JPY and KRW
// go as they are; ISK and UGX have no decimals but Stripe keeps two for them.
func StripeAmount(minor int64, currency string) int64 {
	switch strings.ToUpper(currency) {
	case "ISK", "UGX":
		return minor * 100
	case "MGA":
		return minor / 100
	default:
		return minor
	}
}

func pow10(n int) int64 {
	out := int64(1)
	for range n {
		out *= 10
	}
	return out
}

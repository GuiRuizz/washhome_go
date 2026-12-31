package dto

type StatsPoint struct {
	Period       string  `json:"period"` // first day of the bucket, YYYY-MM-DD
	Orders       int64   `json:"orders"`
	Completed    int64   `json:"completed"`
	Cancelled    int64   `json:"cancelled"`
	Revenue      float64 `json:"revenue"`
	RevenueCents int64   `json:"revenueCents"`
}

type StatsTotals struct {
	Orders             int64   `json:"orders"`
	Completed          int64   `json:"completed"`
	Cancelled          int64   `json:"cancelled"`
	Revenue            float64 `json:"revenue"`
	RevenueCents       int64   `json:"revenueCents"`
	AverageTicket      float64 `json:"averageTicket"`
	PlatformFee        float64 `json:"platformFee"`
	PlatformFeePercent float64 `json:"platformFeePercent"`
}

type TopWasher struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	PhotoURL        string  `json:"photoUrl,omitempty"`
	Rating          float64 `json:"rating"`
	RatingCount     int     `json:"ratingCount"`
	CompletedOrders int64   `json:"completedOrders"`
	Revenue         float64 `json:"revenue"`
}

// AdminStats is the dashboard payload. Revenue counts completed orders only.
type AdminStats struct {
	From       string       `json:"from"`
	To         string       `json:"to"`
	GroupBy    string       `json:"groupBy"`
	// Every number is about the orders in Currency; Currencies lists the ones
	// with orders in the period. Amounts of two currencies are never added.
	Currency   string       `json:"currency"`
	Currencies []string     `json:"currencies"`
	Totals     StatsTotals  `json:"totals"`
	Series     []StatsPoint `json:"series"`
	TopWashers []TopWasher  `json:"topWashers"`
}

package services

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/pricing"
	"gorm.io/gorm"
)

// AdminService computes dashboard metrics for administrators.
type AdminService struct {
	db  *gorm.DB
	cfg *config.Config
}

func NewAdminService(db *gorm.DB, cfg *config.Config) *AdminService {
	return &AdminService{db: db, cfg: cfg}
}

const topWashersLimit = 10

// Stats aggregates the orders in one currency created in [from, to] (whole
// days, server timezone).
// shortcut: buckets in Go over the raw rows so SQLite and Postgres behave the same;
// move the grouping to SQL if the order volume grows past a few hundred thousand.
func (s *AdminService) Stats(ctx context.Context, from, to time.Time, groupBy, currency string) (*dto.AdminStats, error) {
	start := startOfDay(from)
	end := startOfDay(to).AddDate(0, 0, 1)

	inPeriod := func() *gorm.DB {
		return s.db.WithContext(ctx).Model(&models.Order{}).Where("created_at >= ? AND created_at < ?", start.UTC(), end.UTC())
	}
	currencies := []string{}
	if err := inPeriod().Distinct("currency").Order("currency").Pluck("currency", &currencies).Error; err != nil {
		return nil, err
	}
	var orders []models.Order
	if err := inPeriod().
		Select("id", "status", "total_cents", "provider_id", "created_at").
		Where("currency = ?", currency).
		Find(&orders).Error; err != nil {
		return nil, err
	}

	series := map[string]*dto.StatsPoint{}
	var keys []string
	for t := bucketStart(start, groupBy); t.Before(end); t = nextBucket(t, groupBy) {
		key := t.Format("2006-01-02")
		series[key] = &dto.StatsPoint{Period: key}
		keys = append(keys, key)
	}

	out := &dto.AdminStats{From: start.Format("2006-01-02"), To: to.Format("2006-01-02"), GroupBy: groupBy, Currency: currency, Currencies: currencies}
	type washerAgg struct {
		completed    int64
		revenueCents int64
	}
	washers := map[string]*washerAgg{}
	var revenueCents int64

	for _, o := range orders {
		point := series[bucketStart(o.CreatedAt.In(time.Local), groupBy).Format("2006-01-02")]
		if point == nil {
			continue
		}
		point.Orders++
		out.Totals.Orders++
		switch o.Status {
		case models.OrderCompleted:
			point.Completed++
			point.RevenueCents += o.TotalCents
			out.Totals.Completed++
			revenueCents += o.TotalCents
			if o.ProviderID != nil {
				agg := washers[*o.ProviderID]
				if agg == nil {
					agg = &washerAgg{}
					washers[*o.ProviderID] = agg
				}
				agg.completed++
				agg.revenueCents += o.TotalCents
			}
		case models.OrderCancelled:
			point.Cancelled++
			out.Totals.Cancelled++
		}
	}

	for _, key := range keys {
		p := series[key]
		p.Revenue = pricing.Major(p.RevenueCents, currency)
		out.Series = append(out.Series, *p)
	}

	feeCents := int64(math.Round(float64(revenueCents) * s.cfg.PlatformFeePercent / 100))
	out.Totals.RevenueCents = revenueCents
	out.Totals.Revenue = pricing.Major(revenueCents, currency)
	out.Totals.PlatformFee = pricing.Major(feeCents, currency)
	out.Totals.PlatformFeePercent = s.cfg.PlatformFeePercent
	if out.Totals.Completed > 0 {
		out.Totals.AverageTicket = pricing.Major(int64(math.Round(float64(revenueCents)/float64(out.Totals.Completed))), currency)
	}

	ids := make([]string, 0, len(washers))
	for id := range washers {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := washers[ids[i]], washers[ids[j]]
		if a.completed != b.completed {
			return a.completed > b.completed
		}
		return a.revenueCents > b.revenueCents
	})
	if len(ids) > topWashersLimit {
		ids = ids[:topWashersLimit]
	}
	out.TopWashers = []dto.TopWasher{}
	if len(ids) > 0 {
		var users []models.User
		if err := s.db.WithContext(ctx).Preload("Provider").Where("id IN ?", ids).Find(&users).Error; err != nil {
			return nil, err
		}
		byID := map[string]models.User{}
		for _, u := range users {
			byID[u.ID] = u
		}
		for _, id := range ids {
			u := byID[id]
			w := dto.TopWasher{
				ID:              id,
				Name:            u.Name,
				PhotoURL:        u.PhotoURL,
				CompletedOrders: washers[id].completed,
				Revenue:         pricing.Major(washers[id].revenueCents, currency),
			}
			if u.Provider != nil {
				w.Rating = u.Provider.Rating
				w.RatingCount = u.Provider.RatingCount
			}
			out.TopWashers = append(out.TopWashers, w)
		}
	}
	if out.Series == nil {
		out.Series = []dto.StatsPoint{}
	}
	return out, nil
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.In(time.Local).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

// bucketStart returns the first day of the bucket containing t (weeks start on Monday).
func bucketStart(t time.Time, groupBy string) time.Time {
	day := startOfDay(t)
	switch groupBy {
	case "week":
		offset := (int(day.Weekday()) + 6) % 7
		return day.AddDate(0, 0, -offset)
	case "month":
		return time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.Local)
	default:
		return day
	}
}

func nextBucket(t time.Time, groupBy string) time.Time {
	switch groupBy {
	case "week":
		return t.AddDate(0, 0, 7)
	case "month":
		return t.AddDate(0, 1, 0)
	default:
		return t.AddDate(0, 0, 1)
	}
}

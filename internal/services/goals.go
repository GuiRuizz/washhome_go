package services

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// lifetimeStart is the period start of goals that never renew.
var lifetimeStart = time.Unix(0, 0).UTC()

// GoalPeriodBounds returns the period that contains now: [start, end).
func GoalPeriodBounds(period models.GoalPeriod, now time.Time) (time.Time, *time.Time) {
	b := now.In(brasilia)
	switch period {
	case models.GoalWeekly:
		back := (int(b.Weekday()) - int(time.Monday) + 7) % 7
		start := time.Date(b.Year(), b.Month(), b.Day()-back, 0, 0, 0, 0, brasilia)
		end := start.AddDate(0, 0, 7)
		return start, &end
	case models.GoalMonthly:
		start := time.Date(b.Year(), b.Month(), 1, 0, 0, 0, 0, brasilia)
		end := start.AddDate(0, 1, 0)
		return start, &end
	default:
		return lifetimeStart, nil
	}
}

type GoalService struct {
	db *gorm.DB
}

func NewGoalService(db *gorm.DB) *GoalService { return &GoalService{db: db} }

// goalProgress is what the Washer did in [start, now): completed orders, or
// the share of those orders already credited to the wallet (an unpaid order
// counts only once its payment arrives, like "Ganho total"). Goals pay in BRL,
// so only orders in Brazil count.
func goalProgress(tx *gorm.DB, providerID string, metric models.GoalMetric, start time.Time) (int64, error) {
	var n int64
	q := tx.Model(&models.Order{}).Where("orders.country = ? AND orders.provider_id = ? AND orders.status = ? AND orders.completed_at >= ?", models.BaseCountry, providerID, models.OrderCompleted, start.UTC())
	if metric == models.GoalEarnings {
		err := q.Joins("JOIN wallet_entries ON wallet_entries.order_id = orders.id AND wallet_entries.kind = ? AND wallet_entries.currency = ?", models.EntryServiceCredit, models.BaseCurrency).
			Select("COALESCE(SUM(wallet_entries.amount_cents), 0)").Scan(&n).Error
		return n, err
	}
	err := q.Count(&n).Error
	return n, err
}

// CheckGoals pays every level the Washer has reached and not been paid for in
// the current period. Safe to call any number of times, also in parallel: the
// achievement's unique index lets each level pay once.
func CheckGoals(ctx context.Context, db *gorm.DB, providerID string, now time.Time) error {
	var goals []models.Goal
	if err := db.WithContext(ctx).Preload("Levels").Where("active = ?", true).Find(&goals).Error; err != nil {
		return err
	}
	for _, g := range goals {
		start, _ := GoalPeriodBounds(g.Period, now)
		done, err := goalProgress(db.WithContext(ctx), providerID, g.Metric, start)
		if err != nil {
			return err
		}
		for _, l := range g.Levels {
			if done < l.Target {
				continue
			}
			err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				a := models.GoalAchievement{ProviderID: providerID, GoalID: g.ID, Level: l.Level, PeriodStart: start.UTC(),
					Title: g.Title, Metric: g.Metric, Target: l.Target, BonusCents: l.BonusCents}
				res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&a)
				if res.Error != nil || res.RowsAffected == 0 || l.BonusCents <= 0 {
					return res.Error
				}
				key := "goal:" + a.ID
				return tx.Create(&models.WalletEntry{
					ProviderID: providerID, Kind: models.EntryGoalBonus, AmountCents: l.BonusCents,
					AvailableAt: now.UTC(), UniqueKey: &key,
					Note: "Bônus: " + g.Title + " · nível " + strconv.Itoa(l.Level),
				}).Error
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// ForProvider lists the active goals with the Washer's progress in the current
// period and the last level reached (of any goal).
func (s *GoalService) ForProvider(ctx context.Context, providerID string) (*dto.ProviderGoals, error) {
	now := time.Now()
	db := s.db.WithContext(ctx)
	var goals []models.Goal
	if err := db.Preload("Levels").Where("active = ?", true).Order("created_at").Find(&goals).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	var abroad int64
	if err := db.Model(&models.ProviderProfile{}).Where("user_id = ? AND country <> ?", providerID, models.BaseCountry).Count(&abroad).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	if abroad > 0 {
		goals = nil
	}
	out := &dto.ProviderGoals{Goals: make([]dto.ProviderGoal, 0, len(goals))}
	for _, g := range goals {
		start, end := GoalPeriodBounds(g.Period, now)
		done, err := goalProgress(db, providerID, g.Metric, start)
		if err != nil {
			return nil, httpx.Internal(err)
		}
		var reached []int
		if err := db.Model(&models.GoalAchievement{}).Where("provider_id = ? AND goal_id = ? AND period_start = ?", providerID, g.ID, start.UTC()).
			Pluck("level", &reached).Error; err != nil {
			return nil, httpx.Internal(err)
		}
		item := dto.ProviderGoal{ID: g.ID, Title: g.Title, Metric: g.Metric, Period: g.Period, Progress: done, PeriodEndsAt: end,
			Levels: make([]dto.ProviderGoalLevel, len(g.Levels))}
		sortLevels(g.Levels)
		for i, l := range g.Levels {
			item.Levels[i] = dto.ProviderGoalLevel{Level: l.Level, Target: l.Target, BonusCents: l.BonusCents, Achieved: contains(reached, l.Level)}
		}
		out.Goals = append(out.Goals, item)
	}
	var last models.GoalAchievement
	err := db.Where("provider_id = ?", providerID).Order("created_at DESC").First(&last).Error
	if err == nil {
		out.LastAchievement = &last
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, httpx.Internal(err)
	}
	return out, nil
}

func contains(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func sortLevels(ls []models.GoalLevel) {
	sort.Slice(ls, func(i, j int) bool { return ls[i].Level < ls[j].Level })
}

// ---- admin

func (s *GoalService) List(ctx context.Context) ([]models.Goal, error) {
	var goals []models.Goal
	if err := s.db.WithContext(ctx).Preload("Levels").Order("created_at").Find(&goals).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	for i := range goals {
		sortLevels(goals[i].Levels)
	}
	return goals, nil
}

// validateGoal checks the input and numbers the levels 1..n by target.
func validateGoal(in *dto.GoalInput) error {
	in.Title = strings.TrimSpace(in.Title)
	if len(in.Title) < 3 {
		return httpx.ValidationError("o título deve ter ao menos 3 caracteres")
	}
	switch in.Metric {
	case models.GoalWashes, models.GoalEarnings:
	default:
		return httpx.ValidationError("tipo de meta inválido")
	}
	switch in.Period {
	case models.GoalWeekly, models.GoalMonthly, models.GoalLifetime:
	default:
		return httpx.ValidationError("período inválido")
	}
	if len(in.Levels) == 0 || len(in.Levels) > 10 {
		return httpx.ValidationError("informe de 1 a 10 níveis")
	}
	sort.Slice(in.Levels, func(i, j int) bool { return in.Levels[i].Target < in.Levels[j].Target })
	for i, l := range in.Levels {
		if l.Target < 1 || l.BonusCents < 0 {
			return httpx.ValidationError("cada nível precisa de uma meta maior que zero e um bônus não negativo")
		}
		if i > 0 && l.Target == in.Levels[i-1].Target {
			return httpx.ValidationError("dois níveis não podem ter a mesma meta")
		}
	}
	return nil
}

func levelsFrom(in dto.GoalInput, goalID string) []models.GoalLevel {
	out := make([]models.GoalLevel, len(in.Levels))
	for i, l := range in.Levels {
		out[i] = models.GoalLevel{GoalID: goalID, Level: i + 1, Target: l.Target, BonusCents: l.BonusCents}
	}
	return out
}

func (s *GoalService) Create(ctx context.Context, in dto.GoalInput) (*models.Goal, error) {
	if err := validateGoal(&in); err != nil {
		return nil, err
	}
	goal := models.Goal{Title: in.Title, Metric: in.Metric, Period: in.Period, Active: in.Active == nil || *in.Active}
	goal.Levels = levelsFrom(in, "")
	if err := s.db.WithContext(ctx).Create(&goal).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return &goal, nil
}

// Update replaces the goal and its levels. Levels already paid stay paid.
func (s *GoalService) Update(ctx context.Context, id string, in dto.GoalInput) (*models.Goal, error) {
	if err := validateGoal(&in); err != nil {
		return nil, err
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.Goal{}).Where("id = ?", id).Updates(map[string]any{
			"title": in.Title, "metric": in.Metric, "period": in.Period, "active": in.Active == nil || *in.Active,
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return httpx.NotFound("meta não encontrada")
		}
		if err := tx.Where("goal_id = ?", id).Delete(&models.GoalLevel{}).Error; err != nil {
			return err
		}
		return tx.Create(levelsFrom(in, id)).Error
	})
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) {
			return nil, err
		}
		return nil, httpx.Internal(err)
	}
	var goal models.Goal
	if err := s.db.WithContext(ctx).Preload("Levels").First(&goal, "id = ?", id).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	sortLevels(goal.Levels)
	return &goal, nil
}

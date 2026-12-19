package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type GoalMetric string

const (
	GoalWashes   GoalMetric = "washes"   // completed orders
	GoalEarnings GoalMetric = "earnings" // the Washer's share of completed orders, in cents
)

type GoalPeriod string

const (
	GoalWeekly   GoalPeriod = "weekly"   // Monday 00:00 to Sunday 23:59 (Brasília)
	GoalMonthly  GoalPeriod = "monthly"  // calendar month (Brasília)
	GoalLifetime GoalPeriod = "lifetime" // never renews
)

// Goal is a target the admin sets for Washers, with levels; each level reached
// pays its bonus once per period.
type Goal struct {
	ID        string      `gorm:"type:char(36);primaryKey" json:"id"`
	Title     string      `gorm:"size:80;not null" json:"title"`
	Metric    GoalMetric  `gorm:"size:20;not null" json:"metric"`
	Period    GoalPeriod  `gorm:"size:20;not null" json:"period"`
	Active    bool        `gorm:"not null;default:true;index" json:"active"`
	Levels    []GoalLevel `gorm:"constraint:OnDelete:CASCADE" json:"levels"`
	CreatedAt time.Time   `json:"createdAt"`
	UpdatedAt time.Time   `json:"updatedAt"`
}

func (g *Goal) BeforeCreate(*gorm.DB) error {
	if g.ID == "" {
		g.ID = uuid.NewString()
	}
	return nil
}

// GoalLevel: Target is a count of washes or an amount in cents, by the goal's metric.
type GoalLevel struct {
	ID         string `gorm:"type:char(36);primaryKey" json:"id"`
	GoalID     string `gorm:"type:char(36);not null;index" json:"-"`
	Level      int    `gorm:"not null" json:"level"`
	Target     int64  `gorm:"not null" json:"target"`
	BonusCents int64  `gorm:"not null" json:"bonusCents"`
}

func (l *GoalLevel) BeforeCreate(*gorm.DB) error {
	if l.ID == "" {
		l.ID = uuid.NewString()
	}
	return nil
}

// GoalAchievement records a level a Washer reached in a period and the bonus
// paid. It keeps a copy of the goal's title and numbers, since the admin can
// change them later. Write-once.
type GoalAchievement struct {
	ID          string     `gorm:"type:char(36);primaryKey" json:"id"`
	ProviderID  string     `gorm:"type:char(36);not null;uniqueIndex:idx_goal_achievement" json:"-"`
	GoalID      string     `gorm:"type:char(36);not null;uniqueIndex:idx_goal_achievement" json:"goalId"`
	Level       int        `gorm:"not null;uniqueIndex:idx_goal_achievement" json:"level"`
	PeriodStart time.Time  `gorm:"not null;uniqueIndex:idx_goal_achievement" json:"periodStart"`
	Title       string     `gorm:"size:80;not null" json:"title"`
	Metric      GoalMetric `gorm:"size:20;not null" json:"metric"`
	Target      int64      `gorm:"not null" json:"target"`
	BonusCents  int64      `gorm:"not null" json:"bonusCents"`
	CreatedAt   time.Time  `gorm:"index" json:"achievedAt"`
}

func (a *GoalAchievement) BeforeCreate(*gorm.DB) error {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	return nil
}
func (a *GoalAchievement) BeforeUpdate(*gorm.DB) error { return errWalletImmutable }
func (a *GoalAchievement) BeforeDelete(*gorm.DB) error { return errWalletImmutable }

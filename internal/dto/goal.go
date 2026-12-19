package dto

import (
	"time"

	"github.com/washhome/api/internal/models"
)

// GoalInput creates or replaces a goal. Levels are numbered by target, lowest first.
type GoalInput struct {
	Title  string            `json:"title" binding:"required,max=80"`
	Metric models.GoalMetric `json:"metric" binding:"required"`
	Period models.GoalPeriod `json:"period" binding:"required"`
	Active *bool             `json:"active"`
	Levels []struct {
		Target     int64 `json:"target"`
		BonusCents int64 `json:"bonusCents"`
	} `json:"levels" binding:"required"`
}

type ProviderGoalLevel struct {
	Level      int   `json:"level"`
	Target     int64 `json:"target"`
	BonusCents int64 `json:"bonusCents"`
	Achieved   bool  `json:"achieved"`
}

// ProviderGoal: Progress and Target are washes or cents, by Metric.
// PeriodEndsAt is empty for goals that never renew.
type ProviderGoal struct {
	ID           string              `json:"id"`
	Title        string              `json:"title"`
	Metric       models.GoalMetric   `json:"metric"`
	Period       models.GoalPeriod   `json:"period"`
	Progress     int64               `json:"progress"`
	PeriodEndsAt *time.Time          `json:"periodEndsAt,omitempty"`
	Levels       []ProviderGoalLevel `json:"levels"`
}

type ProviderGoals struct {
	LastAchievement *models.GoalAchievement `json:"lastAchievement"`
	Goals           []ProviderGoal          `json:"goals"`
}

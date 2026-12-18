package dto

import "time"

// FeatureFlag is a feature as the admin panel shows it.
type FeatureFlag struct {
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Web         bool      `json:"web"`
	App         bool      `json:"app"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// UpdateFeatureFlagRequest changes one or both platforms; a missing field
// keeps its value.
type UpdateFeatureFlagRequest struct {
	Web *bool `json:"web"`
	App *bool `json:"app"`
}

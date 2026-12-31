package dto

import (
	"time"

	"github.com/washhome/api/internal/models"
)

// User is the public representation of an account.
type User struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Email         string      `json:"email"`
	Phone         string      `json:"phone"`
	PhotoURL      string      `json:"photoUrl,omitempty"`
	Role          models.Role `json:"role"`
	EmailVerified bool        `json:"emailVerified"`
	TutorialDone  bool        `json:"tutorialDone"`
	CreatedAt     time.Time   `json:"createdAt"`
	Provider      *Provider   `json:"provider,omitempty"`
}

// Provider mirrors the Flutter "Washer" entity.
type Provider struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	PhotoURL        string    `json:"photoUrl,omitempty"`
	Rating          float64   `json:"rating"`
	RatingCount     int       `json:"ratingCount"`
	Phone           string    `json:"phone"`
	Bio             string    `json:"bio,omitempty"`
	Tools           string    `json:"tools"`
	Lat             float64   `json:"lat"`
	Lng             float64   `json:"lng"`
	IsAvailable     bool      `json:"isAvailable"`
	IsVerified      bool      `json:"isVerified"`
	Country         string    `json:"country"`
	HasPixKey       bool      `json:"hasPixKey"`
	StripeOnboarded bool      `json:"stripeOnboarded"`
	TotalEarned     float64   `json:"totalEarned"`
	CreatedAt       time.Time `json:"createdAt,omitempty"`
}

type UserResponse struct {
	User User `json:"user"`
}

type AvailabilityRequest struct {
	IsAvailable bool `json:"isAvailable"`
}

type AuthResponse struct {
	User         User   `json:"user"`
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	TokenType    string `json:"tokenType"`
	ExpiresIn    int64  `json:"expiresIn"`
}

func FromUser(u models.User) User {
	out := User{
		ID:            u.ID,
		Name:          u.Name,
		Email:         u.Email,
		Phone:         u.Phone,
		PhotoURL:      u.PhotoURL,
		Role:          u.Role,
		EmailVerified: u.EmailVerified,
		TutorialDone:  u.TutorialDone,
		CreatedAt:     u.CreatedAt,
	}
	if u.Provider != nil {
		p := FromProvider(*u.Provider, u)
		out.Provider = &p
	}
	return out
}

func FromProvider(profile models.ProviderProfile, user models.User) Provider {
	if user.ID == "" {
		user = profile.User
	}
	return Provider{
		ID:              user.ID,
		Name:            user.Name,
		PhotoURL:        user.PhotoURL,
		Rating:          profile.Rating,
		RatingCount:     profile.RatingCount,
		Phone:           user.Phone,
		Bio:             profile.Bio,
		Tools:           profile.Tools,
		Lat:             profile.Lat,
		Lng:             profile.Lng,
		IsAvailable:     profile.IsAvailable,
		IsVerified:      profile.IsVerified,
		Country:         profile.Country,
		HasPixKey:       profile.PixKey != "",
		StripeOnboarded: profile.StripeOnboarded,
		TotalEarned:     CentsToReais(profile.TotalEarningsCents),
		CreatedAt:       profile.CreatedAt,
	}
}

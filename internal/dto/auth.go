package dto

import (
	"time"

	"github.com/washhome/api/internal/models"
)

// ---- Requests ----

type RegisterRequest struct {
	Name     string      `json:"name" binding:"required,min=2,max=120"`
	Email    string      `json:"email" binding:"required,email,max=190"`
	Phone    string      `json:"phone" binding:"required,min=8,max=32"`
	Password string      `json:"password" binding:"required,min=6,max=72"`
	Role     models.Role `json:"role" binding:"omitempty,oneof=customer provider"`
}

type LoginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

type GoogleAuthRequest struct {
	IDToken string `json:"idToken" binding:"required"`
	// Optional; only "customer" is accepted (Google sign-in is customers only).
	Role models.Role `json:"role" binding:"omitempty,oneof=customer provider"`
}

type RefreshRequest struct {
	RefreshToken string `json:"refreshToken" binding:"required"`
}

type LogoutRequest struct {
	RefreshToken string `json:"refreshToken" binding:"required"`
}

type ForgotPasswordRequest struct {
	Email string `json:"email" binding:"required,email"`
}

type ResetPasswordRequest struct {
	Email       string `json:"email" binding:"required,email"`
	Code        string `json:"code" binding:"required,len=6,numeric"`
	NewPassword string `json:"newPassword" binding:"required,min=6,max=72"`
}

type UpdateProfileRequest struct {
	Name     *string `json:"name" binding:"omitempty,min=2,max=120"`
	Phone    *string `json:"phone" binding:"omitempty,min=8,max=32"`
	PhotoURL *string `json:"photoUrl" binding:"omitempty,url,max=500"`
	// TutorialDone is set once the user closes the tips shown after login.
	TutorialDone *bool `json:"tutorialDone"`
}

type BecomeProviderRequest struct {
	Bio   string  `json:"bio" binding:"omitempty,max=500"`
	Tools string  `json:"tools" binding:"omitempty,max=255"`
	Lat   float64 `json:"lat" binding:"omitempty,gte=-90,lte=90"`
	Lng   float64 `json:"lng" binding:"omitempty,gte=-180,lte=180"`
}

type UpdateProviderRequest struct {
	Bio         *string  `json:"bio" binding:"omitempty,max=500"`
	Tools       *string  `json:"tools" binding:"omitempty,max=255"`
	Lat         *float64 `json:"lat" binding:"omitempty,gte=-90,lte=90"`
	Lng         *float64 `json:"lng" binding:"omitempty,gte=-180,lte=180"`
	IsAvailable *bool    `json:"isAvailable"`
	Country     *string  `json:"country" binding:"omitempty,len=2"`
	PhotoURL    *string  `json:"photoUrl" binding:"omitempty,url,max=500"`
}

type ForgotPasswordResponse struct {
	Message string `json:"message"`
	// ResetCode is only returned outside production and without an e-mail
	// provider, to make local testing possible.
	ResetCode string `json:"resetCode,omitempty"`
}

type RefreshTokenPair struct {
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken"`
	TokenType    string    `json:"tokenType"`
	ExpiresIn    int64     `json:"expiresIn"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

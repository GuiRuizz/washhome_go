package services

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/security"
	"gorm.io/gorm"
)

// AuthService handles account creation, login and session lifecycle.
type AuthService struct {
	db     *gorm.DB
	cfg    *config.Config
	tokens *security.TokenManager
}

type AuthResult struct {
	User         models.User
	AccessToken  string
	RefreshToken string
	ExpiresIn    int64
}

func NewAuthService(db *gorm.DB, cfg *config.Config, tokens *security.TokenManager) *AuthService {
	return &AuthService{db: db, cfg: cfg, tokens: tokens}
}

func (s *AuthService) Register(ctx context.Context, req dto.RegisterRequest) (*AuthResult, error) {
	email := normalizeEmail(req.Email)
	var count int64
	if err := s.db.WithContext(ctx).Model(&models.User{}).Where("email = ?", email).Count(&count).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	if count > 0 {
		return nil, httpx.Conflict("já existe uma conta com este e-mail")
	}

	hash, err := security.HashPassword(req.Password)
	if err != nil {
		return nil, httpx.Internal(err)
	}

	role := req.Role
	if role == "" {
		role = models.RoleCustomer
	}
	user := models.User{
		Name:         strings.TrimSpace(req.Name),
		Email:        email,
		Phone:        strings.TrimSpace(req.Phone),
		PasswordHash: hash,
		Role:         role,
		Status:       models.UserStatusActive,
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&user).Error; err != nil {
			return err
		}
		if role == models.RoleProvider {
			profile := models.ProviderProfile{UserID: user.ID, Rating: 5, IsAvailable: true}
			if err := tx.Create(&profile).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, httpx.Conflict("já existe uma conta com este e-mail")
		}
		return nil, httpx.Internal(err)
	}

	if err := s.loadUser(ctx, &user); err != nil {
		return nil, err
	}
	return s.issueTokens(ctx, &user)
}

func (s *AuthService) Login(ctx context.Context, req dto.LoginRequest) (*AuthResult, error) {
	var user models.User
	err := s.db.WithContext(ctx).Preload("Provider").Where("email = ?", normalizeEmail(req.Email)).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, httpx.Unauthorized("e-mail ou senha incorretos")
	}
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if user.Status != models.UserStatusActive {
		return nil, httpx.Forbidden("conta bloqueada")
	}
	if !security.CheckPassword(user.PasswordHash, req.Password) {
		return nil, httpx.Unauthorized("e-mail ou senha incorretos")
	}
	return s.issueTokens(ctx, &user)
}

// LoginWithGoogle validates a Google ID token and creates/links the account.
// Google sign-in is for customers only: Washers and admins use e-mail and password.
func (s *AuthService) LoginWithGoogle(ctx context.Context, idToken string, requestedRole models.Role) (*AuthResult, error) {
	if !s.cfg.GoogleEnabled() {
		return nil, httpx.ServiceUnavailable("login com Google não configurado")
	}
	if requestedRole != "" && requestedRole != models.RoleCustomer {
		return nil, httpx.Forbidden(errGoogleCustomersOnly)
	}
	identity, err := VerifyGoogleIDToken(ctx, idToken, s.cfg.GoogleClientIDs)
	if err != nil {
		return nil, httpx.Unauthorized("token do Google inválido")
	}
	if !identity.EmailVerified {
		return nil, httpx.Unauthorized("e-mail do Google não verificado")
	}

	email := normalizeEmail(identity.Email)
	var user models.User
	err = s.db.WithContext(ctx).Preload("Provider").Where("google_id = ? OR email = ?", identity.Subject, email).First(&user).Error
	switch {
	case err == nil:
		if user.Role != models.RoleCustomer {
			return nil, httpx.Forbidden(errGoogleCustomersOnly)
		}
		if user.GoogleID == nil {
			user.GoogleID = &identity.Subject
			if user.PhotoURL == "" {
				user.PhotoURL = identity.Picture
			}
			if user.EmailVerified == false {
				user.EmailVerified = true
			}
			if err := s.db.WithContext(ctx).Model(&user).Updates(map[string]interface{}{
				"google_id":      identity.Subject,
				"photo_url":      user.PhotoURL,
				"email_verified": true,
			}).Error; err != nil {
				return nil, httpx.Internal(err)
			}
		}
	case errors.Is(err, gorm.ErrRecordNotFound):
		role := models.RoleCustomer
		name := identity.Name
		if strings.TrimSpace(name) == "" {
			name = strings.Split(email, "@")[0]
		}
		user = models.User{
			Name:          name,
			Email:         email,
			PhotoURL:      identity.Picture,
			GoogleID:      &identity.Subject,
			EmailVerified: true,
			Role:          role,
			Status:        models.UserStatusActive,
		}
		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&user).Error; err != nil {
				return err
			}
			if role == models.RoleProvider {
				profile := models.ProviderProfile{UserID: user.ID, Rating: 5, IsAvailable: true}
				return tx.Create(&profile).Error
			}
			return nil
		}); err != nil {
			if isUniqueViolation(err) {
				return nil, httpx.Conflict("já existe uma conta com este e-mail")
			}
			return nil, httpx.Internal(err)
		}
	default:
		return nil, httpx.Internal(err)
	}

	if user.Status != models.UserStatusActive {
		return nil, httpx.Forbidden("conta bloqueada")
	}
	if err := s.loadUser(ctx, &user); err != nil {
		return nil, err
	}
	return s.issueTokens(ctx, &user)
}

const errGoogleCustomersOnly = "o login com Google é só para clientes; Washers e administradores entram com e-mail e senha"

func (s *AuthService) Refresh(ctx context.Context, rawToken string) (*AuthResult, error) {
	hash := security.HashToken(rawToken)
	var stored models.RefreshToken
	err := s.db.WithContext(ctx).Where("token_hash = ?", hash).First(&stored).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, httpx.Unauthorized("refresh token inválido")
	}
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if !stored.Active(time.Now()) {
		return nil, httpx.Unauthorized("refresh token expirado ou revogado")
	}

	var user models.User
	if err := s.db.WithContext(ctx).Preload("Provider").First(&user, "id = ?", stored.UserID).Error; err != nil {
		return nil, httpx.Unauthorized("usuário não encontrado")
	}
	if user.Status != models.UserStatusActive {
		return nil, httpx.Forbidden("conta bloqueada")
	}

	now := time.Now()
	if err := s.db.WithContext(ctx).Model(&stored).Update("revoked_at", now).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return s.issueTokens(ctx, &user)
}

func (s *AuthService) Logout(ctx context.Context, rawToken string) error {
	hash := security.HashToken(rawToken)
	now := time.Now()
	return s.db.WithContext(ctx).Model(&models.RefreshToken{}).
		Where("token_hash = ? AND revoked_at IS NULL", hash).
		Update("revoked_at", now).Error
}

// ForgotPassword always returns the same public response to avoid leaking which
// e-mails exist. The raw token is only exposed in non-production environments.
func (s *AuthService) ForgotPassword(ctx context.Context, email string) (string, error) {
	var user models.User
	err := s.db.WithContext(ctx).Where("email = ?", normalizeEmail(email)).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", httpx.Internal(err)
	}

	raw, hash, err := security.NewRandomToken()
	if err != nil {
		return "", httpx.Internal(err)
	}
	token := models.PasswordResetToken{
		UserID:    user.ID,
		TokenHash: hash,
		ExpiresAt: time.Now().Add(s.cfg.ResetTokenTTL),
	}
	if err := s.db.WithContext(ctx).Create(&token).Error; err != nil {
		return "", httpx.Internal(err)
	}
	slog.Info("password reset requested", "user_id", user.ID, "email", user.Email, "expires_at", token.ExpiresAt)
	return raw, nil
}

func (s *AuthService) ResetPassword(ctx context.Context, rawToken, newPassword string) error {
	hash := security.HashToken(rawToken)
	var token models.PasswordResetToken
	err := s.db.WithContext(ctx).Where("token_hash = ?", hash).First(&token).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return httpx.BadRequest("token de recuperação inválido")
	}
	if err != nil {
		return httpx.Internal(err)
	}
	if !token.Active(time.Now()) {
		return httpx.BadRequest("token de recuperação expirado")
	}

	passwordHash, err := security.HashPassword(newPassword)
	if err != nil {
		return httpx.Internal(err)
	}
	now := time.Now()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.User{}).Where("id = ?", token.UserID).
			Update("password_hash", passwordHash).Error; err != nil {
			return err
		}
		if err := tx.Model(&token).Update("used_at", now).Error; err != nil {
			return err
		}
		return tx.Model(&models.RefreshToken{}).
			Where("user_id = ? AND revoked_at IS NULL", token.UserID).
			Update("revoked_at", now).Error
	})
}

func (s *AuthService) CurrentUser(ctx context.Context, userID string) (*models.User, error) {
	var user models.User
	if err := s.db.WithContext(ctx).Preload("Provider").First(&user, "id = ?", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("usuário não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	return &user, nil
}

func (s *AuthService) UpdateProfile(ctx context.Context, userID string, req dto.UpdateProfileRequest) (*models.User, error) {
	updates := map[string]interface{}{}
	if req.Name != nil {
		updates["name"] = strings.TrimSpace(*req.Name)
	}
	if req.Phone != nil {
		updates["phone"] = strings.TrimSpace(*req.Phone)
	}
	if req.PhotoURL != nil {
		updates["photo_url"] = strings.TrimSpace(*req.PhotoURL)
	}
	if len(updates) > 0 {
		result := s.db.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(updates)
		if result.Error != nil {
			return nil, httpx.Internal(result.Error)
		}
		if result.RowsAffected == 0 {
			return nil, httpx.NotFound("usuário não encontrado")
		}
	}
	return s.CurrentUser(ctx, userID)
}

// BecomeProvider upgrades a customer account into a provider and creates the
// provider profile when needed.
func (s *AuthService) BecomeProvider(ctx context.Context, userID string, req dto.BecomeProviderRequest) (*models.User, error) {
	var user models.User
	if err := s.db.WithContext(ctx).Preload("Provider").First(&user, "id = ?", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("usuário não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if user.Role == models.RoleAdmin {
		return nil, httpx.Forbidden("administradores não podem se tornar prestadores")
	}

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if user.Role != models.RoleProvider {
			if err := tx.Model(&user).Update("role", models.RoleProvider).Error; err != nil {
				return err
			}
		}
		if user.Provider == nil {
			profile := models.ProviderProfile{
				UserID:      user.ID,
				Bio:         req.Bio,
				Tools:       req.Tools,
				Lat:         req.Lat,
				Lng:         req.Lng,
				Rating:      5,
				IsAvailable: true,
			}
			return tx.Create(&profile).Error
		}
		updates := map[string]interface{}{}
		if req.Bio != "" {
			updates["bio"] = req.Bio
		}
		if req.Tools != "" {
			updates["tools"] = req.Tools
		}
		if req.Lat != 0 {
			updates["lat"] = req.Lat
		}
		if req.Lng != 0 {
			updates["lng"] = req.Lng
		}
		if len(updates) == 0 {
			return nil
		}
		return tx.Model(user.Provider).Updates(updates).Error
	})
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return s.CurrentUser(ctx, userID)
}

func (s *AuthService) issueTokens(ctx context.Context, user *models.User) (*AuthResult, error) {
	access, expiresAt, err := s.tokens.IssueAccess(user.ID, user.Role)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	rawRefresh, hash, err := security.NewRandomToken()
	if err != nil {
		return nil, httpx.Internal(err)
	}
	refresh := models.RefreshToken{
		UserID:    user.ID,
		TokenHash: hash,
		ExpiresAt: time.Now().Add(s.cfg.RefreshTokenTTL),
	}
	if err := s.db.WithContext(ctx).Create(&refresh).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return &AuthResult{
		User:         *user,
		AccessToken:  access,
		RefreshToken: rawRefresh,
		ExpiresIn:    int64(time.Until(expiresAt).Seconds()),
	}, nil
}

func (s *AuthService) loadUser(ctx context.Context, user *models.User) error {
	if err := s.db.WithContext(ctx).Preload("Provider").First(user, "id = ?", user.ID).Error; err != nil {
		return httpx.Internal(err)
	}
	return nil
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate")
}

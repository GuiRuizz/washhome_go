package services

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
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
	mail   ResetCodeSender
}

// ResetCodeSender delivers password recovery codes (see mailer.Mailer).
type ResetCodeSender interface {
	SendResetCode(ctx context.Context, to, name, code string, ttl time.Duration) error
}

const (
	// A new code can be requested once a minute, up to 5 times an hour, and
	// each one takes 5 guesses: 25 tries an hour against a million codes.
	resetCodeCooldown = time.Minute
	resetCodesPerHour = 5
	resetCodeAttempts = 5
)

type AuthResult struct {
	User         models.User
	AccessToken  string
	RefreshToken string
	ExpiresIn    int64
}

// NewAuthService builds the service. mail may be nil: codes are then not sent.
func NewAuthService(db *gorm.DB, cfg *config.Config, tokens *security.TokenManager, mail ResetCodeSender) *AuthService {
	return &AuthService{db: db, cfg: cfg, tokens: tokens, mail: mail}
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
			profile := models.ProviderProfile{UserID: user.ID, Rating: 5}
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
				profile := models.ProviderProfile{UserID: user.ID, Rating: 5}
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

// ForgotPassword e-mails a recovery code. The caller must answer the same way
// whatever happens here, to avoid leaking which e-mails exist. It returns the
// code for local testing, or "" when none was created.
func (s *AuthService) ForgotPassword(ctx context.Context, email string) (string, error) {
	db := s.db.WithContext(ctx)
	var user models.User
	err := db.Where("email = ?", normalizeEmail(email)).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", httpx.Internal(err)
	}

	now := time.Now()
	var recent []models.PasswordResetToken
	if err := db.Where("user_id = ? AND created_at > ?", user.ID, now.Add(-time.Hour).UTC()).
		Order("created_at DESC").Find(&recent).Error; err != nil {
		return "", httpx.Internal(err)
	}
	if len(recent) >= resetCodesPerHour || (len(recent) > 0 && now.Sub(recent[0].CreatedAt) < resetCodeCooldown) {
		slog.Info("password reset request ignored: too many codes", "user_id", user.ID)
		return "", nil
	}

	code, err := security.NewResetCode()
	if err != nil {
		return "", httpx.Internal(err)
	}
	id := uuid.NewString()
	token := models.PasswordResetToken{
		ID:        id,
		UserID:    user.ID,
		TokenHash: security.HashResetCode(s.cfg.JWTSecret, id, code),
		ExpiresAt: now.Add(s.cfg.ResetTokenTTL).UTC(),
	}
	if err := db.Create(&token).Error; err != nil {
		return "", httpx.Internal(err)
	}
	slog.Info("password reset requested", "user_id", user.ID, "expires_at", token.ExpiresAt)

	if s.mail != nil {
		// In the background, so the response time doesn't tell whether the
		// account exists.
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer cancel()
			if err := s.mail.SendResetCode(ctx, user.Email, user.Name, code, s.cfg.ResetTokenTTL); err != nil {
				slog.Error("password reset e-mail not sent", "user_id", user.ID, "error", err)
			}
		}()
	}
	return code, nil
}

// ResetPassword sets a new password using the latest code sent to the e-mail
// and ends every open session. All failures look the same to the caller.
func (s *AuthService) ResetPassword(ctx context.Context, email, code, newPassword string) error {
	db := s.db.WithContext(ctx)
	invalid := httpx.BadRequest("código inválido ou expirado")

	var user models.User
	err := db.Where("email = ?", normalizeEmail(email)).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return invalid
	}
	if err != nil {
		return httpx.Internal(err)
	}
	var token models.PasswordResetToken
	err = db.Where("user_id = ?", user.ID).Order("created_at DESC").First(&token).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return invalid
	}
	if err != nil {
		return httpx.Internal(err)
	}

	// Count the guess before checking it, in one statement, so parallel
	// requests can't get extra tries.
	now := time.Now().UTC()
	claim := db.Model(&models.PasswordResetToken{}).
		Where("id = ? AND used_at IS NULL AND expires_at > ? AND attempts < ?", token.ID, now, resetCodeAttempts).
		Update("attempts", gorm.Expr("attempts + 1"))
	if claim.Error != nil {
		return httpx.Internal(claim.Error)
	}
	hash := security.HashResetCode(s.cfg.JWTSecret, token.ID, code)
	if claim.RowsAffected == 0 || subtle.ConstantTimeCompare([]byte(hash), []byte(token.TokenHash)) != 1 {
		return invalid
	}

	passwordHash, err := security.HashPassword(newPassword)
	if err != nil {
		return httpx.Internal(err)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		used := tx.Model(&models.PasswordResetToken{}).Where("id = ? AND used_at IS NULL", token.ID).Update("used_at", now)
		if used.Error != nil {
			return used.Error
		}
		if used.RowsAffected == 0 {
			return invalid
		}
		if err := tx.Model(&models.User{}).Where("id = ?", user.ID).
			Update("password_hash", passwordHash).Error; err != nil {
			return err
		}
		return tx.Model(&models.RefreshToken{}).
			Where("user_id = ? AND revoked_at IS NULL", user.ID).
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
	if req.TutorialDone != nil {
		updates["tutorial_done"] = *req.TutorialDone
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
			// tutorial_done goes back to false so the new Washer sees the Washer tips.
			if err := tx.Model(&user).Updates(map[string]any{"role": models.RoleProvider, "tutorial_done": false}).Error; err != nil {
				return err
			}
		}
		if user.Provider == nil {
			profile := models.ProviderProfile{
				UserID: user.ID,
				Bio:    req.Bio,
				Tools:  req.Tools,
				Lat:    req.Lat,
				Lng:    req.Lng,
				Rating: 5,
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

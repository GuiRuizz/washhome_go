package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime configuration, loaded from environment variables.
type Config struct {
	Env  string
	Port string

	DatabaseURL string
	DBDriver    string

	JWTSecret       string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration
	ResetTokenTTL   time.Duration

	GoogleClientIDs []string

	// ResendAPIKey enables e-mails. EmailFrom must use a domain verified there.
	ResendAPIKey string
	EmailFrom    string

	// UploadDir stores files sent by users (photos) when no S3 bucket is set.
	UploadDir string
	// S3* point at an S3-compatible bucket (MinIO, R2, B2, AWS). Empty
	// S3Endpoint keeps files in UploadDir.
	S3Endpoint              string
	S3AccessKey             string
	S3SecretKey             string
	S3Bucket                string
	S3Region                string
	StripeSecretKey         string
	StripePublishableKey    string
	StripeWebhookSecret     string
	StripeCurrency          string
	StripeConnectRefreshURL string
	StripeConnectReturnURL  string

	// PlatformFeePercent is the percentage kept by Wash Home on every settled
	// order. The rest is transferred to the provider's Stripe Connect account.
	PlatformFeePercent float64

	// DetailCNAEs are the activity codes (7 digits) a CNPJ needs, as main or
	// secondary activity, to open a detail shop. BrasilAPIURL is where CNPJs
	// are looked up (changed only by tests).
	DetailCNAEs  []string
	BrasilAPIURL string

	// GoogleMapsAPIKey searches addresses outside Brazil (Places API); empty
	// turns the search off. Secret: only the API uses it.
	GoogleMapsAPIKey string
	GooglePlacesURL  string

	FrontendURL  string
	CORSOrigins  []string
	LogLevel     string
	SeedDatabase bool
	// SeedDemo also inserts demo accounts and sample products. The accounts,
	// one of them an admin, are created with DemoPassword.
	SeedDemo     bool
	DemoPassword string

	// AdminEmail and AdminPassword create the first admin on startup.
	AdminEmail    string
	AdminPassword string
}

// Load reads the configuration from the environment, applying safe defaults
// for local development.
func Load() (*Config, error) {
	if err := loadDotEnv(".env"); err != nil {
		return nil, err
	}

	cfg := &Config{
		Env:                     getenv("APP_ENV", "development"),
		Port:                    getenv("PORT", "8080"),
		DatabaseURL:             getenv("DATABASE_URL", "washhome.db"),
		DBDriver:                strings.ToLower(getenv("DB_DRIVER", "")),
		JWTSecret:               getenv("JWT_SECRET", ""),
		AccessTokenTTL:          getDuration("JWT_ACCESS_TTL", 30*time.Minute),
		RefreshTokenTTL:         getDuration("JWT_REFRESH_TTL", 30*24*time.Hour),
		ResetTokenTTL:           getDuration("PASSWORD_RESET_TTL", 15*time.Minute),
		GoogleClientIDs:         splitCSV(getenv("GOOGLE_CLIENT_IDS", getenv("GOOGLE_CLIENT_ID", ""))),
		ResendAPIKey:            getenv("RESEND_API_KEY", ""),
		EmailFrom:               getenv("EMAIL_FROM", ""),
		UploadDir:               getenv("UPLOAD_DIR", "uploads"),
		S3Endpoint:              getenv("S3_ENDPOINT", ""),
		S3AccessKey:             getenv("S3_ACCESS_KEY", ""),
		S3SecretKey:             getenv("S3_SECRET_KEY", ""),
		S3Bucket:                getenv("S3_BUCKET", "washhome"),
		S3Region:                getenv("S3_REGION", ""),
		StripeSecretKey:         getenv("STRIPE_SECRET_KEY", ""),
		StripePublishableKey:    getenv("STRIPE_PUBLISHABLE_KEY", ""),
		StripeWebhookSecret:     getenv("STRIPE_WEBHOOK_SECRET", ""),
		StripeCurrency:          strings.ToLower(getenv("STRIPE_CURRENCY", "brl")),
		StripeConnectRefreshURL: getenv("STRIPE_CONNECT_REFRESH_URL", ""),
		StripeConnectReturnURL:  getenv("STRIPE_CONNECT_RETURN_URL", ""),
		PlatformFeePercent:      getFloat("PLATFORM_FEE_PERCENT", 15),
		DetailCNAEs:             splitCSV(getenv("DETAIL_CNAES", "4520005")),
		BrasilAPIURL:            strings.TrimRight(getenv("BRASILAPI_URL", "https://brasilapi.com.br"), "/"),
		GoogleMapsAPIKey:        getenv("GOOGLE_MAPS_API_KEY", ""),
		GooglePlacesURL:         strings.TrimRight(getenv("GOOGLE_PLACES_URL", "https://places.googleapis.com"), "/"),
		FrontendURL:             getenv("FRONTEND_URL", "http://localhost:3000"),
		CORSOrigins:             splitCSV(getenv("CORS_ORIGINS", "*")),
		LogLevel:                strings.ToLower(getenv("LOG_LEVEL", "info")),
		SeedDatabase:            getBool("SEED_DATABASE", true),
		AdminEmail:              strings.ToLower(getenv("ADMIN_EMAIL", "")),
		AdminPassword:           getenv("ADMIN_PASSWORD", ""),
	}
	cfg.SeedDemo = getBool("SEED_DEMO", !cfg.IsProduction())
	cfg.DemoPassword = getenv("SEED_DEMO_PASSWORD", "123456")

	if cfg.DBDriver == "" {
		switch {
		case strings.HasPrefix(cfg.DatabaseURL, "postgres://"), strings.HasPrefix(cfg.DatabaseURL, "postgresql://"):
			cfg.DBDriver = "postgres"
		case strings.HasPrefix(cfg.DatabaseURL, "mysql://"):
			cfg.DBDriver = "mysql"
		default:
			cfg.DBDriver = "sqlite"
		}
	}

	if cfg.StripeConnectRefreshURL == "" {
		cfg.StripeConnectRefreshURL = cfg.FrontendURL + "/provider/stripe/refresh"
	}
	if cfg.StripeConnectReturnURL == "" {
		cfg.StripeConnectReturnURL = cfg.FrontendURL + "/provider/stripe/return"
	}

	if cfg.Env == "production" {
		if cfg.JWTSecret == "" {
			return nil, fmt.Errorf("JWT_SECRET is required in production")
		}
		if len(cfg.JWTSecret) < 32 {
			return nil, fmt.Errorf("JWT_SECRET must have at least 32 characters in production")
		}
		// The SQLite default would be wiped on every deploy of a container.
		if getenv("DATABASE_URL", "") == "" {
			return nil, fmt.Errorf("DATABASE_URL is required in production")
		}
		// The default is public and one of the demo accounts is an admin.
		if cfg.SeedDemo && len(cfg.DemoPassword) < 12 {
			return nil, fmt.Errorf("SEED_DEMO_PASSWORD must have at least 12 characters with SEED_DEMO in production")
		}
	}
	if cfg.JWTSecret == "" {
		cfg.JWTSecret = "washhome-development-secret-change-me-please"
	}

	if (cfg.AdminEmail == "") != (cfg.AdminPassword == "") {
		return nil, fmt.Errorf("set ADMIN_EMAIL and ADMIN_PASSWORD together")
	}
	// bcrypt rejects passwords over 72 bytes.
	if len(cfg.DemoPassword) > 72 {
		return nil, fmt.Errorf("SEED_DEMO_PASSWORD must have at most 72 characters")
	}
	if n := len(cfg.AdminPassword); n > 0 && (n < 12 || n > 72) {
		return nil, fmt.Errorf("ADMIN_PASSWORD must have between 12 and 72 characters")
	}

	if cfg.PlatformFeePercent < 0 || cfg.PlatformFeePercent > 100 {
		return nil, fmt.Errorf("PLATFORM_FEE_PERCENT must be between 0 and 100")
	}
	if cfg.ResendAPIKey != "" && cfg.EmailFrom == "" {
		return nil, fmt.Errorf("EMAIL_FROM is required with RESEND_API_KEY")
	}
	if cfg.AccessTokenTTL <= 0 || cfg.RefreshTokenTTL <= 0 {
		return nil, fmt.Errorf("token TTLs must be positive")
	}

	return cfg, nil
}

func (c *Config) IsProduction() bool { return c.Env == "production" }

func (c *Config) StripeEnabled() bool { return c.StripeSecretKey != "" }

func (c *Config) EmailEnabled() bool { return c.ResendAPIKey != "" }

func (c *Config) GoogleEnabled() bool { return len(c.GoogleClientIDs) > 0 }

func getenv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func getDuration(key string, fallback time.Duration) time.Duration {
	raw := getenv(key, "")
	if raw == "" {
		return fallback
	}
	if d, err := time.ParseDuration(raw); err == nil {
		return d
	}
	if seconds, err := strconv.Atoi(raw); err == nil {
		return time.Duration(seconds) * time.Second
	}
	return fallback
}

func getFloat(key string, fallback float64) float64 {
	raw := getenv(key, "")
	if raw == "" {
		return fallback
	}
	if f, err := strconv.ParseFloat(raw, 64); err == nil {
		return f
	}
	return fallback
}

func getBool(key string, fallback bool) bool {
	raw := getenv(key, "")
	if raw == "" {
		return fallback
	}
	if b, err := strconv.ParseBool(raw); err == nil {
		return b
	}
	return fallback
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

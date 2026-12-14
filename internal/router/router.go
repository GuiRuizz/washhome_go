package router

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/handlers"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/security"
	"github.com/washhome/api/internal/services"
	"github.com/washhome/api/internal/storage"
	"gorm.io/gorm"
)

// New builds the Gin engine with all services, middleware and routes. store
// keeps uploaded photos (see storage.New).
func New(db *gorm.DB, cfg *config.Config, store storage.Store) *gin.Engine {
	if cfg.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	}

	tokens := security.NewTokenManager(cfg.JWTSecret, cfg.AccessTokenTTL)
	catalog := services.NewCatalogService(db)
	payments := services.NewPaymentService(db, cfg, catalog)
	authService := services.NewAuthService(db, cfg, tokens)
	vehicles := services.NewVehicleService(db)
	addresses := services.NewAddressService(db)
	orders := services.NewOrderService(db, payments, catalog)
	providers := services.NewProviderService(db)
	admin := services.NewAdminService(db, cfg)
	h := handlers.New(db, cfg, authService, catalog, vehicles, addresses, orders, payments, providers, admin)
	h.SetCompletion(services.NewCompletionService(db, orders, store))
	h.SetMedia(services.NewMediaService(db, store))

	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery(), middleware.RequestID(), middleware.CORS(cfg.CORSOrigins))
	r.MaxMultipartMemory = 8 << 20

	r.GET("/healthz", h.Health)
	r.GET("/readyz", h.Ready)
	r.POST("/webhooks/stripe", h.StripeWebhook)

	api := r.Group("/api/v1")

	// ---- Public ----
	api.GET("/config", h.StripeConfig)
	api.GET("/catalog", h.Catalog)
	api.GET("/catalog/time-slots", h.TimeSlots)
	api.POST("/catalog/coupons/validate", h.ValidateCoupon)
	api.GET("/providers", h.ListProviders)
	api.GET("/media/avatars/:user/:file", h.Avatar)
	api.GET("/providers/:id", h.GetProvider)

	authGroup := api.Group("/auth")
	authGroup.Use(middleware.RateLimit(60))
	authGroup.POST("/register", h.Register)
	authGroup.POST("/login", h.Login)
	authGroup.POST("/google", h.GoogleLogin)
	authGroup.POST("/refresh", h.Refresh)
	authGroup.POST("/logout", h.Logout)
	authGroup.POST("/forgot-password", h.ForgotPassword)
	authGroup.POST("/reset-password", h.ResetPassword)

	// ---- Authenticated (customer + provider + admin) ----
	protected := api.Group("")
	protected.Use(middleware.Auth(tokens))

	protected.GET("/users/me", h.Me)
	protected.PATCH("/users/me", h.UpdateMe)
	protected.POST("/users/me/become-provider", h.BecomeProvider)
	protected.PUT("/users/me/photo", h.UploadMyPhoto)
	protected.DELETE("/users/me/photo", h.DeleteMyPhoto)

	protected.GET("/vehicles", h.ListVehicles)
	protected.POST("/vehicles", h.CreateVehicle)
	protected.GET("/vehicles/:id", h.GetVehicle)
	protected.PUT("/vehicles/:id", h.UpdateVehicle)
	protected.DELETE("/vehicles/:id", h.DeleteVehicle)
	protected.POST("/vehicles/:id/primary", h.SetPrimaryVehicle)

	protected.GET("/addresses", h.ListAddresses)
	protected.POST("/addresses", h.CreateAddress)
	protected.GET("/addresses/:id", h.GetAddress)
	protected.PUT("/addresses/:id", h.UpdateAddress)
	protected.DELETE("/addresses/:id", h.DeleteAddress)
	protected.GET("/cep/:cep", h.LookupCEP)

	protected.GET("/orders", h.ListOrders)
	protected.GET("/orders/:id", h.GetOrder)
	protected.POST("/orders/:id/cancel", h.CancelOrder)
	protected.GET("/orders/:id/review", h.GetReview)
	protected.GET("/orders/:id/payment", h.GetOrderPayment)
	protected.GET("/disputes/:id/photos/:index", h.DisputePhoto)

	// ---- Customer-only ----
	customer := protected.Group("")
	customer.Use(middleware.RequireRole(models.RoleCustomer))
	customer.POST("/orders", h.CreateOrder)
	customer.POST("/orders/:id/review", h.CreateReview)
	customer.POST("/orders/:id/payment-intent", h.CreatePaymentIntent)
	customer.POST("/orders/:id/payment/confirm", h.ConfirmPayment)

	// ---- Provider-only ----
	provider := protected.Group("/provider")
	provider.Use(middleware.RequireRole(models.RoleProvider))
	provider.GET("/me", h.ProviderMe)
	provider.PATCH("/me", h.UpdateProviderMe)
	provider.POST("/me/availability", h.SetProviderAvailability)
	provider.GET("/earnings", h.ProviderEarnings)
	provider.POST("/connect/onboarding", h.ProviderConnectOnboarding)
	provider.GET("/orders", h.ListOrders)
	provider.GET("/orders/available", h.AvailableOrders)

	providerOrders := protected.Group("/orders")
	providerOrders.Use(middleware.RequireRole(models.RoleProvider))
	providerOrders.POST("/:id/accept", h.AcceptOrder)
	providerOrders.POST("/:id/advance", h.AdvanceOrder)
	providerOrders.PATCH("/:id/status", h.UpdateOrderStatus)
	providerOrders.POST("/:id/location", h.UpdateOrderLocation)
	providerOrders.POST("/:id/complete", h.CompleteOrder)
	providerOrders.POST("/:id/completion-dispute", h.CreateCompletionDispute)

	// ---- Admin-only ----
	adminGroup := protected.Group("/admin")
	adminGroup.Use(middleware.RequireRole(models.RoleAdmin))
	adminGroup.GET("/stats", h.AdminStats)
	adminGroup.GET("/disputes", h.AdminListDisputes)
	adminGroup.POST("/disputes/:id/approve", h.AdminApproveDispute)
	adminGroup.POST("/disputes/:id/reject", h.AdminRejectDispute)

	r.NoRoute(func(c *gin.Context) {
		httpx.RespondError(c, httpx.NewError(http.StatusNotFound, "route_not_found", "rota não encontrada"))
	})
	r.NoMethod(func(c *gin.Context) {
		httpx.RespondError(c, httpx.NewError(http.StatusMethodNotAllowed, "method_not_allowed", "método não permitido"))
	})

	return r
}

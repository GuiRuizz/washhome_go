package router

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/handlers"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/mailer"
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
	var mail services.ResetCodeSender
	if cfg.EmailEnabled() {
		mail = mailer.New(cfg.ResendAPIKey, cfg.EmailFrom)
	}
	authService := services.NewAuthService(db, cfg, tokens, mail)
	vehicles := services.NewVehicleService(db)
	addresses := services.NewAddressService(db, cfg)
	orders := services.NewOrderService(db, payments, catalog)
	providers := services.NewProviderService(db)
	admin := services.NewAdminService(db, cfg)
	h := handlers.New(db, cfg, authService, catalog, vehicles, addresses, orders, payments, providers, admin)
	h.SetCompletion(services.NewCompletionService(db, orders, store))
	h.SetMedia(services.NewMediaService(db, store))
	h.SetStore(services.NewStoreService(db, store, payments))
	h.SetWallet(services.NewWalletService(db, services.ManualPix{}))
	h.SetFeatures(services.NewFeatureService(db))
	h.SetGoals(services.NewGoalService(db))
	h.SetPricing(services.NewPricingService(db, catalog, payments))
	h.SetDetailShops(services.NewDetailShopService(db, cfg))
	feature := h.RequireFeature
	detailOn := feature(models.FeatureDetail)

	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery(), middleware.RequestID(), middleware.CORS(cfg.CORSOrigins))
	r.MaxMultipartMemory = 8 << 20

	r.GET("/healthz", h.Health)
	r.GET("/readyz", h.Ready)
	r.POST("/webhooks/stripe", h.StripeWebhook)

	api := r.Group("/api/v1")

	// ---- Public ----
	api.GET("/config", h.StripeConfig)
	api.GET("/features", h.Features)
	api.GET("/catalog", h.Catalog)
	api.GET("/countries", h.Countries)
	api.GET("/catalog/time-slots", h.TimeSlots)
	api.POST("/catalog/coupons/validate", feature(models.FeatureCoupons), h.ValidateCoupon)
	api.GET("/providers", h.ListProviders)
	api.GET("/media/avatars/:user/:file", h.Avatar)
	api.GET("/media/products/:product/:file", h.ProductImage)

	// ---- Store (public catalog) ----
	storeOn := feature(models.FeatureStore)
	api.GET("/store/categories", storeOn, h.StoreCategories)
	api.GET("/store/featured", storeOn, h.StoreFeatured)
	api.GET("/store/products", storeOn, h.StoreProducts)
	api.GET("/store/products/facets", storeOn, h.StoreFacets)
	api.GET("/store/products/:slug", storeOn, h.StoreProduct)
	api.GET("/providers/:id", h.GetProvider)

	authGroup := api.Group("/auth")
	authGroup.Use(middleware.RateLimit(60))
	authGroup.POST("/register", h.Register)
	authGroup.POST("/login", h.Login)
	authGroup.POST("/google", feature(models.FeatureGoogleLogin), h.GoogleLogin)
	authGroup.POST("/refresh", h.Refresh)
	authGroup.POST("/logout", h.Logout)
	authGroup.POST("/forgot-password", feature(models.FeaturePasswordReset), h.ForgotPassword)
	authGroup.POST("/reset-password", feature(models.FeaturePasswordReset), h.ResetPassword)

	// ---- Authenticated (customer + provider + admin) ----
	protected := api.Group("")
	protected.Use(middleware.Auth(tokens))

	protected.GET("/users/me", h.Me)
	protected.PATCH("/users/me", h.UpdateMe)
	protected.POST("/users/me/become-provider", h.BecomeProvider)
	protected.GET("/tutorials", h.Tutorials)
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
	// Each search can be billed by Google.
	places := protected.Group("/places", middleware.RateLimit(120))
	places.GET("", h.SuggestPlaces)
	places.GET("/:id", h.Place)

	protected.GET("/orders", h.ListOrders)
	protected.GET("/orders/:id", h.GetOrder)
	protected.POST("/orders/:id/cancel", h.CancelOrder)
	protected.GET("/orders/:id/review", h.GetReview)
	protected.GET("/orders/:id/payment", h.GetOrderPayment)
	protected.GET("/disputes/:id/photos/:index", h.DisputePhoto)
	protected.POST("/orders/:id/photos", h.AddServicePhotos)
	protected.GET("/orders/:id/photos/:photoId", h.ServicePhoto)

	// ---- Customer-only ----
	customer := protected.Group("")
	customer.Use(middleware.RequireRole(models.RoleCustomer))
	customer.POST("/orders", feature(models.FeatureBooking), h.CreateOrder)
	customer.POST("/orders/quote", feature(models.FeatureBooking), h.QuoteOrderPrice)
	customer.POST("/orders/:id/review", feature(models.FeatureReviews), h.CreateReview)
	customer.POST("/orders/:id/payment-intent", h.CreatePaymentIntent)
	customer.POST("/orders/:id/payment/confirm", h.ConfirmPayment)
	customer.GET("/detail-shops", detailOn, h.DetailShops)
	customer.POST("/orders/detail", detailOn, h.CreateDetailOrder)
	customer.POST("/orders/:id/return", h.RequestOrderReturn)

	// ---- Provider-only ----
	provider := protected.Group("/provider")
	provider.Use(middleware.RequireRole(models.RoleProvider))
	provider.GET("/me", h.ProviderMe)
	provider.PATCH("/me", h.UpdateProviderMe)
	provider.POST("/me/availability", h.SetProviderAvailability)
	provider.GET("/earnings", h.ProviderEarnings)
	provider.PUT("/pix-key", h.SetPixKey)
	provider.GET("/wallet", h.Wallet)
	provider.GET("/wallet/preview", h.WalletPreview)
	provider.GET("/goals", h.ProviderGoals)
	provider.POST("/wallet/payouts", feature(models.FeatureWalletPayouts), h.RequestPayout)
	provider.POST("/connect/onboarding", h.ProviderConnectOnboarding)
	provider.GET("/orders", h.ListOrders)
	provider.GET("/orders/available", h.AvailableOrders)
	provider.GET("/detail-shop", h.MyDetailShop)
	provider.PUT("/detail-shop", detailOn, h.SaveMyDetailShop)
	provider.PUT("/detail-shop/settings", detailOn, h.SaveMyDetailShopSettings)

	providerOrders := protected.Group("/orders")
	providerOrders.Use(middleware.RequireRole(models.RoleProvider))
	providerOrders.POST("/:id/accept", h.AcceptOrder)
	providerOrders.POST("/:id/advance", h.AdvanceOrder)
	providerOrders.PATCH("/:id/status", h.UpdateOrderStatus)
	providerOrders.POST("/:id/location", h.UpdateOrderLocation)
	providerOrders.POST("/:id/complete", h.CompleteOrder)
	providerOrders.POST("/:id/completion-dispute", h.CreateCompletionDispute)
	providerOrders.POST("/:id/quote", h.QuoteOrder)
	providerOrders.POST("/:id/decline", h.DeclineOrder)

	// ---- Admin-only ----
	adminGroup := protected.Group("/admin")
	adminGroup.Use(middleware.RequireRole(models.RoleAdmin))
	adminGroup.GET("/stats", h.AdminStats)
	adminGroup.GET("/features", h.AdminFeatures)
	adminGroup.PATCH("/features/:key", h.AdminUpdateFeature)
	adminGroup.GET("/coupons", h.AdminCoupons)
	adminGroup.POST("/coupons", h.AdminCreateCoupon)
	adminGroup.PATCH("/coupons/:id", h.AdminUpdateCoupon)
	adminGroup.GET("/goals", h.AdminGoals)
	adminGroup.POST("/goals", h.AdminCreateGoal)
	adminGroup.PUT("/goals/:id", h.AdminUpdateGoal)
	adminGroup.GET("/pricing", h.AdminPricing)
	adminGroup.PUT("/pricing", h.AdminSavePricing)
	adminGroup.POST("/pricing/preview", h.AdminPreviewPricing)
	adminGroup.GET("/pricing/history", h.AdminPricingHistory)
	adminGroup.POST("/pricing/countries", h.AdminCreateCountry)
	adminGroup.PATCH("/pricing/countries/:code", h.AdminSetCountryActive)
	adminGroup.DELETE("/pricing/countries/:code", h.AdminDeleteCountry)
	adminGroup.GET("/detail-shops", h.AdminDetailShops)
	adminGroup.POST("/detail-shops/:id/review", h.AdminReviewDetailShop)

	// ---- Store: buyers (customers and Washers) ----
	buyers := protected.Group("/store")
	buyers.Use(middleware.RequireRole(models.RoleCustomer, models.RoleProvider), storeOn)
	buyers.GET("/cart", h.StoreCart)
	buyers.PUT("/cart/items/:productId", h.SetStoreCartItem)
	buyers.DELETE("/cart", h.ClearStoreCart)
	buyers.POST("/checkout", h.StoreCheckout)
	buyers.GET("/orders", h.MyStoreOrders)
	buyers.GET("/orders/:id", h.MyStoreOrder)
	buyers.POST("/orders/:id/pay", h.PayStoreOrder)
	buyers.POST("/orders/:id/cancel", h.CancelMyStoreOrder)

	// ---- Store panels: same handlers, scoped to everything (admin) or to
	// the sponsor's own seller (StorePanel). ----
	storePanel := func(g *gin.RouterGroup) {
		g.Use(h.StorePanel)
		g.GET("/products", h.PanelProducts)
		g.POST("/products", h.PanelCreateProduct)
		g.GET("/products/:id", h.PanelProduct)
		g.PATCH("/products/:id", h.PanelUpdateProduct)
		g.DELETE("/products/:id", h.PanelDeleteProduct)
		g.POST("/products/:id/status", h.PanelProductStatus)
		g.POST("/products/:id/images", h.PanelAddProductImages)
		g.DELETE("/products/:id/images/:index", h.PanelDeleteProductImage)
		g.PUT("/products/:id/images/order", h.PanelReorderProductImages)
		g.GET("/products/:id/history", h.PanelProductHistory)
		g.GET("/deliveries", h.PanelDeliveries)
		g.GET("/deliveries/:id", h.PanelDelivery)
		g.POST("/deliveries/:id/status", h.PanelUpdateDelivery)
		g.GET("/stats", h.PanelStats)
	}

	adminStore := protected.Group("/admin/store")
	adminStore.Use(middleware.RequireRole(models.RoleAdmin))
	storePanel(adminStore)
	adminStore.GET("/categories", h.AdminStoreCategories)
	adminStore.POST("/categories", h.AdminSaveCategory)
	adminStore.PATCH("/categories/:id", h.AdminSaveCategory)
	adminStore.DELETE("/categories/:id", h.AdminDeleteCategory)
	adminStore.GET("/sellers", h.AdminSellers)
	adminStore.POST("/sellers", h.AdminCreateSponsor)
	adminStore.PATCH("/sellers/:id", h.AdminUpdateSeller)
	adminStore.GET("/orders", h.AdminStoreOrders)
	adminStore.GET("/orders/:id", h.AdminStoreOrder)
	adminStore.POST("/orders/:id/cancel", h.AdminCancelStoreOrder)

	sponsor := protected.Group("/sponsor")
	sponsor.Use(middleware.RequireRole(models.RoleSponsor))
	sponsor.GET("/me", h.SponsorMe)
	storePanel(sponsor)
	adminGroup.GET("/disputes", h.AdminListDisputes)
	adminGroup.GET("/payouts", h.AdminListPayouts)
	adminGroup.POST("/payouts/:id/status", h.AdminSetPayoutStatus)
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

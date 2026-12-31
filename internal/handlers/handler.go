package handlers

import (
	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/services"
	"gorm.io/gorm"
)

// Handler groups all HTTP handlers and their dependencies.
type Handler struct {
	db       *gorm.DB
	cfg      *config.Config
	auth     *services.AuthService
	catalog  *services.CatalogService
	vehicles *services.VehicleService
	address  *services.AddressService
	orders   *services.OrderService
	payments *services.PaymentService
	provider *services.ProviderService
	admin    *services.AdminService
	// completion is set with SetCompletion (kept out of New's long signature).
	completion *services.CompletionService
	media      *services.MediaService
	store      *services.StoreService
	wallet     *services.WalletService
	features   *services.FeatureService
	goals      *services.GoalService
	pricing    *services.PricingService
	// detailShops is set with SetDetailShops.
	detailShops *services.DetailShopService
}

func (h *Handler) SetWallet(w *services.WalletService) { h.wallet = w }

func (h *Handler) SetCompletion(c *services.CompletionService) { h.completion = c }

func (h *Handler) SetMedia(m *services.MediaService) { h.media = m }

func New(
	db *gorm.DB,
	cfg *config.Config,
	auth *services.AuthService,
	catalog *services.CatalogService,
	vehicles *services.VehicleService,
	address *services.AddressService,
	orders *services.OrderService,
	payments *services.PaymentService,
	provider *services.ProviderService,
	admin *services.AdminService,
) *Handler {
	return &Handler{
		db:       db,
		cfg:      cfg,
		auth:     auth,
		catalog:  catalog,
		vehicles: vehicles,
		address:  address,
		orders:   orders,
		payments: payments,
		provider: provider,
		admin:    admin,
	}
}

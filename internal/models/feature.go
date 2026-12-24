package models

import "time"

// Platform is the client a request comes from: the website or the mobile app.
type Platform string

const (
	PlatformWeb Platform = "web"
	PlatformApp Platform = "app"
)

func (p Platform) Valid() bool { return p == PlatformWeb || p == PlatformApp }

// Feature keys. Each one is checked by the API (where it has routes) and by the
// clients (to hide the entry points).
const (
	FeatureBooking       = "booking"
	FeatureStore         = "store"
	FeatureCoupons       = "coupons"
	FeatureReviews       = "reviews"
	FeatureTracking      = "tracking"
	FeatureService3D     = "service_3d"
	FeatureGoogleLogin   = "google_login"
	FeaturePasswordReset = "password_reset"
	FeatureWalletPayouts = "wallet_payouts"
	FeatureDetail        = "detail"
)

// FeatureDef describes a feature an administrator can switch on and off.
type FeatureDef struct {
	Key         string
	Name        string
	Description string
}

// FeatureCatalog lists every feature flag, in the order the admin panel shows
// them. A new flag needs code in the clients, so the list lives here and not in
// the database; the database only keeps whether each one is on.
var FeatureCatalog = []FeatureDef{
	{FeatureBooking, "Agendamento de lavagens", "Clientes criam novos pedidos de lavagem."},
	{FeatureStore, "Loja", "Catálogo, carrinho, checkout e pedidos da loja."},
	{FeatureCoupons, "Cupons de desconto", "Campo de cupom no agendamento."},
	{FeatureReviews, "Avaliações", "Clientes avaliam o Washer depois da lavagem."},
	{FeatureTracking, "Acompanhamento ao vivo", "Mapa com a posição do Washer a caminho."},
	{FeatureService3D, "Carros 3D", "Carro 3D interativo nos cards de serviço."},
	{FeatureGoogleLogin, "Login com Google", "Entrar e criar conta com a conta Google."},
	{FeaturePasswordReset, "Esqueci a senha", "Redefinir a senha com um código por e-mail."},
	{FeatureWalletPayouts, "Saques Pix", "Washers pedem o saque do saldo da carteira."},
	{FeatureDetail, "Detail com orçamento", "Lojas de detail orçam, buscam e devolvem o carro do cliente."},
}

// FeatureFlag stores whether a feature is on for each platform. Missing rows
// are created switched on when the API starts.
type FeatureFlag struct {
	Key       string    `gorm:"size:64;primaryKey" json:"key"`
	Web       bool      `gorm:"not null" json:"web"`
	App       bool      `gorm:"not null" json:"app"`
	UpdatedBy *string   `gorm:"type:char(36)" json:"updatedBy,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// On reports whether the flag is on for platform. Without a platform (an
// older client that does not say which it is) the feature counts as on if
// either platform has it.
func (f FeatureFlag) On(p Platform) bool {
	switch p {
	case PlatformWeb:
		return f.Web
	case PlatformApp:
		return f.App
	default:
		return f.Web || f.App
	}
}

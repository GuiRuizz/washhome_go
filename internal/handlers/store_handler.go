package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/services"
)

const maxProductUploadBytes = 50 << 20

func (h *Handler) SetStore(s *services.StoreService) { h.store = s }

// storeScope is set by StorePanel: admins manage everything, sponsors only
// their own seller.
const storeScopeKey = "storeScope"

// StorePanel resolves who is managing the store before the panel handlers.
func (h *Handler) StorePanel(c *gin.Context) {
	userID := middleware.CurrentUserID(c)
	switch middleware.CurrentRole(c) {
	case models.RoleAdmin:
		c.Set(storeScopeKey, services.StoreScope{UserID: userID, Admin: true})
	case models.RoleSponsor:
		scope, _, err := h.store.SponsorScope(c.Request.Context(), userID)
		if err != nil {
			httpx.RespondError(c, err)
			c.Abort()
			return
		}
		c.Set(storeScopeKey, scope)
	default:
		httpx.RespondError(c, httpx.Forbidden("você não tem permissão para acessar este recurso"))
		c.Abort()
		return
	}
	c.Next()
}

func storeScope(c *gin.Context) services.StoreScope {
	v, _ := c.Get(storeScopeKey)
	scope, _ := v.(services.StoreScope)
	return scope
}

func productQuery(c *gin.Context) services.ProductQuery {
	page, pageSize := httpx.Pagination(c)
	if c.Query("pageSize") == "" {
		pageSize = 24
	}
	f := services.ProductQuery{
		Text:     c.Query("q"),
		Category: c.Query("category"),
		Sort:     c.Query("sort"),
		InStock:  c.Query("inStock") == "true",
		Page:     page,
		PageSize: pageSize,
		Status:   c.Query("status"),
		SellerID: c.Query("sellerId"),
	}
	for _, b := range strings.Split(c.Query("brand"), ",") {
		if b = strings.TrimSpace(b); b != "" {
			f.Brands = append(f.Brands, b)
		}
	}
	f.MinPrice, _ = strconv.ParseInt(c.Query("minPrice"), 10, 64)
	f.MaxPrice, _ = strconv.ParseInt(c.Query("maxPrice"), 10, 64)
	return f
}

func respondProducts(c *gin.Context, list []models.Product, total int64, f services.ProductQuery) {
	page, pageSize := f.Page, f.PageSize
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 60 {
		pageSize = 24
	}
	httpx.Paginated(c, dto.FromProducts(list), httpx.NewMeta(page, pageSize, total))
}

// ---- Public catalog ----

func (h *Handler) StoreCategories(c *gin.Context) {
	cats, err := h.store.Categories(c.Request.Context(), false)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, cats)
}

func (h *Handler) StoreProducts(c *gin.Context) {
	f := productQuery(c)
	list, total, err := h.store.SearchProducts(c.Request.Context(), f)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	respondProducts(c, list, total, f)
}

func (h *Handler) StoreFacets(c *gin.Context) {
	facets, err := h.store.Facets(c.Request.Context(), productQuery(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, facets)
}

func (h *Handler) StoreFeatured(c *gin.Context) {
	list, err := h.store.Featured(c.Request.Context(), 8)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromProducts(list))
}

func (h *Handler) StoreProduct(c *gin.Context) {
	ctx := c.Request.Context()
	p, err := h.store.PublicProduct(ctx, c.Param("slug"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	related, err := h.store.Related(ctx, p, 4)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, gin.H{"product": dto.FromProduct(*p), "related": dto.FromProducts(related)})
}

// ProductImage serves a product image; a new upload always gets a new name.
func (h *Handler) ProductImage(c *gin.Context) {
	obj, err := h.store.ProductImage(c.Request.Context(), c.Param("product"), c.Param("file"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	serveObject(c, obj, "public, max-age=31536000, immutable")
}

// ---- Cart, checkout and buyer orders ----

func (h *Handler) StoreCart(c *gin.Context) {
	cart, err := h.store.Cart(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, cart)
}

func (h *Handler) SetStoreCartItem(c *gin.Context) {
	var req dto.SetCartItemRequest
	if !bindJSON(c, &req) {
		return
	}
	cart, err := h.store.SetCartItem(c.Request.Context(), middleware.CurrentUserID(c), c.Param("productId"), req.Quantity)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, cart)
}

func (h *Handler) ClearStoreCart(c *gin.Context) {
	userID := middleware.CurrentUserID(c)
	if err := h.store.ClearCart(c.Request.Context(), userID); err != nil {
		httpx.RespondError(c, err)
		return
	}
	h.StoreCart(c)
}

func (h *Handler) StoreCheckout(c *gin.Context) {
	var req dto.CheckoutRequest
	if !bindJSON(c, &req) {
		return
	}
	var ok bool
	if req.IdempotencyKey, ok = idempotencyKey(c); !ok {
		return
	}
	out, err := h.store.Checkout(c.Request.Context(), middleware.CurrentUserID(c), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, out)
}

func (h *Handler) MyStoreOrders(c *gin.Context) {
	page, pageSize := httpx.Pagination(c)
	list, total, err := h.store.BuyerOrders(c.Request.Context(), middleware.CurrentUserID(c), page, pageSize)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	out := make([]dto.StoreOrder, 0, len(list))
	for _, o := range list {
		out = append(out, dto.FromStoreOrder(o))
	}
	httpx.Paginated(c, out, httpx.NewMeta(page, pageSize, total))
}

func (h *Handler) MyStoreOrder(c *gin.Context) {
	order, err := h.store.BuyerOrder(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromStoreOrder(*order))
}

func (h *Handler) PayStoreOrder(c *gin.Context) {
	var req dto.StorePaymentRequest
	if !bindJSON(c, &req) {
		return
	}
	out, err := h.store.StartPayment(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), req.PaymentMethod)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) CancelMyStoreOrder(c *gin.Context) {
	order, err := h.store.CancelOrder(c.Request.Context(), middleware.CurrentUserID(c), false, c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromStoreOrder(*order))
}

// ---- Panel: products (admin and sponsor) ----

func (h *Handler) PanelProducts(c *gin.Context) {
	f := productQuery(c)
	list, total, err := h.store.ManagedProducts(c.Request.Context(), storeScope(c), f)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	respondProducts(c, list, total, f)
}

func (h *Handler) PanelProduct(c *gin.Context) {
	p, err := h.store.ManagedProduct(c.Request.Context(), storeScope(c), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromProduct(*p))
}

func (h *Handler) PanelCreateProduct(c *gin.Context) {
	var in dto.ProductInput
	if !bindJSON(c, &in) {
		return
	}
	p, err := h.store.CreateProduct(c.Request.Context(), storeScope(c), in)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, dto.FromProduct(*p))
}

func (h *Handler) PanelUpdateProduct(c *gin.Context) {
	var in dto.ProductInput
	if !bindJSON(c, &in) {
		return
	}
	p, err := h.store.UpdateProduct(c.Request.Context(), storeScope(c), c.Param("id"), in)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromProduct(*p))
}

func (h *Handler) PanelProductStatus(c *gin.Context) {
	var req dto.ProductStatusRequest
	if !bindJSON(c, &req) {
		return
	}
	p, err := h.store.SetProductStatus(c.Request.Context(), storeScope(c), c.Param("id"), req.Status)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromProduct(*p))
}

func (h *Handler) PanelDeleteProduct(c *gin.Context) {
	if err := h.store.DeleteProduct(c.Request.Context(), storeScope(c), c.Param("id")); err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) PanelAddProductImages(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxProductUploadBytes)
	form, err := c.MultipartForm()
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.RespondError(c, httpx.ValidationError("envie no máximo 50 MB por vez"))
			return
		}
		httpx.RespondError(c, httpx.ValidationError("envie as imagens no campo \"images\""))
		return
	}
	p, err := h.store.AddProductImages(c.Request.Context(), storeScope(c), c.Param("id"), form.File["images"])
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromProduct(*p))
}

func (h *Handler) PanelDeleteProductImage(c *gin.Context) {
	index, err := strconv.Atoi(c.Param("index"))
	if err != nil {
		httpx.RespondError(c, httpx.NotFound("imagem não encontrada"))
		return
	}
	p, err := h.store.DeleteProductImage(c.Request.Context(), storeScope(c), c.Param("id"), index)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromProduct(*p))
}

func (h *Handler) PanelReorderProductImages(c *gin.Context) {
	var req dto.ReorderImagesRequest
	if !bindJSON(c, &req) {
		return
	}
	p, err := h.store.ReorderProductImages(c.Request.Context(), storeScope(c), c.Param("id"), req.Order)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromProduct(*p))
}

type productChange struct {
	ID        string         `json:"id"`
	Action    string         `json:"action"`
	Changes   map[string]any `json:"changes"`
	ActorName string         `json:"actorName"`
	CreatedAt time.Time      `json:"createdAt"`
}

func (h *Handler) PanelProductHistory(c *gin.Context) {
	list, err := h.store.ProductHistory(c.Request.Context(), storeScope(c), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	out := make([]productChange, 0, len(list))
	for _, ch := range list {
		name := ""
		if ch.Actor != nil {
			name = ch.Actor.Name
		}
		out = append(out, productChange{ID: ch.ID, Action: ch.Action, Changes: ch.Changes, ActorName: name, CreatedAt: ch.CreatedAt})
	}
	httpx.OK(c, out)
}

// ---- Panel: deliveries and stats ----

func (h *Handler) PanelDeliveries(c *gin.Context) {
	page, pageSize := httpx.Pagination(c)
	list, total, err := h.store.SellerOrders(c.Request.Context(), storeScope(c), c.Query("status"), page, pageSize)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	out := make([]dto.SellerOrder, 0, len(list))
	for _, so := range list {
		out = append(out, dto.FromSellerOrder(so))
	}
	httpx.Paginated(c, out, httpx.NewMeta(page, pageSize, total))
}

func (h *Handler) PanelDelivery(c *gin.Context) {
	so, err := h.store.SellerOrder(c.Request.Context(), storeScope(c), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromSellerOrder(*so))
}

func (h *Handler) PanelUpdateDelivery(c *gin.Context) {
	var req dto.FulfillmentRequest
	if !bindJSON(c, &req) {
		return
	}
	so, err := h.store.UpdateFulfillment(c.Request.Context(), storeScope(c), c.Param("id"), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromSellerOrder(*so))
}

func (h *Handler) PanelStats(c *gin.Context) {
	days, _ := strconv.Atoi(c.DefaultQuery("days", "30"))
	if days < 1 || days > 365 {
		days = 30
	}
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		loc = time.UTC
	}
	now := time.Now().In(loc)
	to := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)
	from := to.AddDate(0, 0, -days)
	stats, err := h.store.Stats(c.Request.Context(), storeScope(c), from, to)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, stats)
}

// SponsorMe returns the seller the signed-in sponsor manages.
func (h *Handler) SponsorMe(c *gin.Context) {
	_, seller, err := h.store.SponsorScope(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromSeller(*seller))
}

// ---- Admin only: categories, sellers, full orders ----

func (h *Handler) AdminStoreCategories(c *gin.Context) {
	cats, err := h.store.Categories(c.Request.Context(), true)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, cats)
}

func (h *Handler) AdminSaveCategory(c *gin.Context) {
	var in dto.CategoryInput
	if !bindJSON(c, &in) {
		return
	}
	cat, err := h.store.SaveCategory(c.Request.Context(), c.Param("id"), in)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromCategory(*cat))
}

func (h *Handler) AdminDeleteCategory(c *gin.Context) {
	if err := h.store.DeleteCategory(c.Request.Context(), c.Param("id")); err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) AdminSellers(c *gin.Context) {
	list, err := h.store.Sellers(c.Request.Context())
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, list)
}

func (h *Handler) AdminCreateSponsor(c *gin.Context) {
	var req dto.CreateSellerRequest
	if !bindJSON(c, &req) {
		return
	}
	seller, err := h.store.CreateSponsor(c.Request.Context(), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, seller)
}

func (h *Handler) AdminUpdateSeller(c *gin.Context) {
	var in dto.SellerInput
	if !bindJSON(c, &in) {
		return
	}
	seller, err := h.store.UpdateSeller(c.Request.Context(), c.Param("id"), in)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, seller)
}

func (h *Handler) AdminStoreOrders(c *gin.Context) {
	page, pageSize := httpx.Pagination(c)
	list, total, err := h.store.AdminOrders(c.Request.Context(), c.Query("status"), c.Query("q"), page, pageSize)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	out := make([]dto.StoreOrder, 0, len(list))
	for _, o := range list {
		out = append(out, dto.FromStoreOrder(o))
	}
	httpx.Paginated(c, out, httpx.NewMeta(page, pageSize, total))
}

func (h *Handler) AdminStoreOrder(c *gin.Context) {
	order, err := h.store.AdminOrder(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromStoreOrder(*order))
}

func (h *Handler) AdminCancelStoreOrder(c *gin.Context) {
	order, err := h.store.CancelOrder(c.Request.Context(), middleware.CurrentUserID(c), true, c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromStoreOrder(*order))
}

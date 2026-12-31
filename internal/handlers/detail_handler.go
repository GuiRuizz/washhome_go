package handlers

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/services"
)

func (h *Handler) SetDetailShops(s *services.DetailShopService) { h.detailShops = s }

// ---- Washer: their detail shop ----

func (h *Handler) MyDetailShop(c *gin.Context) {
	shop, err := h.detailShops.Mine(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromDetailShop(*shop))
}

func (h *Handler) SaveMyDetailShop(c *gin.Context) {
	var req dto.DetailShopRequest
	if !bindJSON(c, &req) {
		return
	}
	shop, err := h.detailShops.Save(c.Request.Context(), middleware.CurrentUserID(c), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromDetailShop(*shop))
}

func (h *Handler) SaveMyDetailShopSettings(c *gin.Context) {
	var req dto.ShopSettings
	if !bindJSON(c, &req) {
		return
	}
	shop, err := h.detailShops.SaveSettings(c.Request.Context(), middleware.CurrentUserID(c), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromDetailShop(*shop))
}

// ---- Customer: choose a shop and ask for a quote ----

func (h *Handler) DetailShops(c *gin.Context) {
	var pickupAt time.Time
	if raw := c.Query("pickupAt"); raw != "" {
		var err error
		if pickupAt, err = time.Parse(time.RFC3339, raw); err != nil {
			httpx.RespondError(c, httpx.ValidationError("horário de busca inválido"))
			return
		}
	}
	cards, err := h.detailShops.Available(c.Request.Context(), middleware.CurrentUserID(c), c.Query("addressId"), pickupAt, c.Query("timeZone"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, cards)
}

func (h *Handler) CreateDetailOrder(c *gin.Context) {
	var req dto.CreateDetailOrderRequest
	if !bindJSON(c, &req) {
		return
	}
	if req.CouponCode != "" && !h.featureOn(c, models.FeatureCoupons) {
		return
	}
	var ok bool
	if req.IdempotencyKey, ok = idempotencyKey(c); !ok {
		return
	}
	order, err := h.orders.CreateDetail(c.Request.Context(), middleware.CurrentUserID(c), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, h.present(c, *order))
}

func (h *Handler) RequestOrderReturn(c *gin.Context) {
	order, err := h.orders.RequestReturn(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	h.respondOrder(c, 200, order)
}

// ---- Washer: quote or decline ----

func (h *Handler) QuoteOrder(c *gin.Context) {
	var req dto.QuoteRequest
	if !bindJSON(c, &req) {
		return
	}
	order, err := h.orders.QuoteDetail(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, h.present(c, *order))
}

func (h *Handler) DeclineOrder(c *gin.Context) {
	var req dto.DeclineOrderRequest
	if !bindJSON(c, &req) {
		return
	}
	order, err := h.orders.Decline(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), req.Reason)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, h.present(c, *order))
}

// ---- Admin: review shops ----

func adminShop(shop models.DetailShop) dto.DetailShop {
	out := dto.FromDetailShop(shop)
	if shop.User != nil {
		out.Owner = &dto.Customer{ID: shop.User.ID, Name: shop.User.Name, Phone: shop.User.Phone}
	}
	return out
}

func (h *Handler) AdminDetailShops(c *gin.Context) {
	status := c.DefaultQuery("status", string(models.DetailShopPending))
	if status == "all" {
		status = ""
	}
	shops, err := h.detailShops.List(c.Request.Context(), status)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	out := make([]dto.DetailShop, len(shops))
	for i, shop := range shops {
		out[i] = adminShop(shop)
	}
	httpx.OK(c, out)
}

func (h *Handler) AdminReviewDetailShop(c *gin.Context) {
	var req dto.ReviewDetailShopRequest
	if !bindJSON(c, &req) {
		return
	}
	shop, err := h.detailShops.Review(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), *req.Approve, req.Reason)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, adminShop(*shop))
}

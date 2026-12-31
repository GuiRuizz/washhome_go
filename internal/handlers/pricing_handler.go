package handlers

import (
	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/services"
)

// The pricing page. The router only lets administrators in.

func (h *Handler) SetPricing(p *services.PricingService) { h.pricing = p }

func respond[T any](c *gin.Context, data T, err error) {
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	httpx.OK(c, data)
}

func (h *Handler) AdminPricing(c *gin.Context) {
	data, err := h.pricing.Get(c.Request.Context())
	respond(c, data, err)
}

func (h *Handler) AdminPreviewPricing(c *gin.Context) {
	var in dto.PricingInput
	if !bindJSON(c, &in) {
		return
	}
	data, err := h.pricing.Preview(c.Request.Context(), in)
	respond(c, data, err)
}

func (h *Handler) AdminSavePricing(c *gin.Context) {
	var in dto.PricingInput
	if !bindJSON(c, &in) {
		return
	}
	data, err := h.pricing.Save(c.Request.Context(), middleware.CurrentUserID(c), in)
	respond(c, data, err)
}

func (h *Handler) AdminCreateCountry(c *gin.Context) {
	var in dto.PricingCountryInput
	if !bindJSON(c, &in) {
		return
	}
	data, err := h.pricing.CreateCountry(c.Request.Context(), middleware.CurrentUserID(c), in)
	respond(c, data, err)
}

func (h *Handler) AdminSetCountryActive(c *gin.Context) {
	var in dto.CountryActiveInput
	if !bindJSON(c, &in) {
		return
	}
	data, err := h.pricing.SetCountryActive(c.Request.Context(), middleware.CurrentUserID(c), c.Param("code"), *in.Active)
	respond(c, data, err)
}

func (h *Handler) AdminDeleteCountry(c *gin.Context) {
	data, err := h.pricing.DeleteCountry(c.Request.Context(), middleware.CurrentUserID(c), c.Param("code"))
	respond(c, data, err)
}

func (h *Handler) AdminPricingHistory(c *gin.Context) {
	page, pageSize := httpx.Pagination(c)
	rows, total, err := h.pricing.History(c.Request.Context(), page, pageSize)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Paginated(c, rows, httpx.NewMeta(page, pageSize, total))
}

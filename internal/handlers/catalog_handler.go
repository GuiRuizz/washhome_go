package handlers

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
)

func (h *Handler) Catalog(c *gin.Context) {
	catalog, err := h.catalog.GetCatalog(c.Request.Context())
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, catalog)
}

func (h *Handler) TimeSlots(c *gin.Context) {
	raw := c.Query("date")
	if raw == "" {
		raw = time.Now().Format("2006-01-02")
	}
	date, err := time.ParseInLocation("2006-01-02", raw, time.Local)
	if err != nil {
		httpx.RespondError(c, httpx.BadRequest("date deve estar no formato YYYY-MM-DD"))
		return
	}
	slots, err := h.catalog.GetTimeSlots(c.Request.Context(), date)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, slots)
}

func (h *Handler) ValidateCoupon(c *gin.Context) {
	var req dto.CouponValidateRequest
	if !bindJSON(c, &req) {
		return
	}
	result, err := h.catalog.ValidateCoupon(c.Request.Context(), req.Code)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, result)
}

func (h *Handler) AdminCoupons(c *gin.Context) {
	coupons, err := h.catalog.ListCoupons(c.Request.Context())
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, coupons)
}

func (h *Handler) AdminCreateCoupon(c *gin.Context) {
	var in dto.CouponInput
	if !bindJSON(c, &in) {
		return
	}
	coupon, err := h.catalog.CreateCoupon(c.Request.Context(), in)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, coupon)
}

func (h *Handler) AdminUpdateCoupon(c *gin.Context) {
	var in dto.CouponInput
	if !bindJSON(c, &in) {
		return
	}
	if in.Active == nil {
		httpx.RespondError(c, httpx.BadRequest("informe active"))
		return
	}
	coupon, err := h.catalog.SetCouponActive(c.Request.Context(), c.Param("id"), *in.Active)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, coupon)
}

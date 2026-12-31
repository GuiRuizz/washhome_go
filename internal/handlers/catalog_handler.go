package handlers

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
)

func (h *Handler) Catalog(c *gin.Context) {
	catalog, err := h.catalog.GetCatalog(c.Request.Context(), c.DefaultQuery("country", models.BaseCountry))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	httpx.OK(c, catalog)
}

// Countries lists where washes can be ordered.
func (h *Handler) Countries(c *gin.Context) {
	countries, err := h.catalog.Countries(c.Request.Context())
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	httpx.OK(c, countries)
}

// TimeSlots lists the hours of a day (?date=), in the zone of the address
// (?timeZone=, default the server's).
func (h *Handler) TimeSlots(c *gin.Context) {
	loc := time.Local
	if name := c.Query("timeZone"); name != "" {
		var err error
		if loc, err = time.LoadLocation(name); err != nil {
			httpx.RespondError(c, httpx.ValidationError("fuso horário inválido"))
			return
		}
	}
	raw := c.Query("date")
	if raw == "" {
		raw = time.Now().In(loc).Format("2006-01-02")
	}
	date, err := time.ParseInLocation("2006-01-02", raw, loc)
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

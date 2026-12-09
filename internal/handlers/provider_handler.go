package handlers

import (
	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
)

func (h *Handler) ListProviders(c *gin.Context) {
	page, pageSize := httpx.Pagination(c)
	availableOnly := c.Query("available") == "true"
	profiles, total, err := h.provider.List(c.Request.Context(), availableOnly, page, pageSize)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	out := make([]dto.Provider, 0, len(profiles))
	for _, profile := range profiles {
		out = append(out, dto.FromProvider(profile, profile.User))
	}
	httpx.Paginated(c, out, httpx.NewMeta(page, pageSize, total))
}

func (h *Handler) GetProvider(c *gin.Context) {
	profile, err := h.provider.GetByUserID(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromProvider(*profile, profile.User))
}

func (h *Handler) ProviderMe(c *gin.Context) {
	profile, err := h.provider.GetByUserID(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromProvider(*profile, profile.User))
}

func (h *Handler) UpdateProviderMe(c *gin.Context) {
	var req dto.UpdateProviderRequest
	if !bindJSON(c, &req) {
		return
	}
	profile, err := h.provider.UpdateMine(c.Request.Context(), middleware.CurrentUserID(c), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromProvider(*profile, profile.User))
}

func (h *Handler) SetProviderAvailability(c *gin.Context) {
	var req dto.AvailabilityRequest
	if !bindJSON(c, &req) {
		return
	}
	profile, err := h.provider.SetAvailability(c.Request.Context(), middleware.CurrentUserID(c), req.IsAvailable)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromProvider(*profile, profile.User))
}

func (h *Handler) ProviderEarnings(c *gin.Context) {
	summary, err := h.provider.Earnings(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, summary)
}

func (h *Handler) ProviderConnectOnboarding(c *gin.Context) {
	user, err := h.auth.CurrentUser(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	profile, err := h.provider.GetByUserID(c.Request.Context(), user.ID)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	response, err := h.payments.CreateConnectOnboarding(c.Request.Context(), *user, profile)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, response)
}

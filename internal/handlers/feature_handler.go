package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/services"
)

// PlatformHeader tells the API which client sent the request: "web" (the
// website's server) or "app" (the mobile app).
const PlatformHeader = "X-Client-Platform"

func (h *Handler) SetFeatures(f *services.FeatureService) { h.features = f }

func clientPlatform(c *gin.Context) models.Platform {
	p := models.Platform(c.GetHeader(PlatformHeader))
	if !p.Valid() {
		return ""
	}
	return p
}

var errFeatureDisabled = httpx.NewError(http.StatusForbidden, "feature_disabled", "este recurso está indisponível no momento")

// featureOn reports whether key is on for the client of this request. It
// writes the error response itself when the answer is no.
func (h *Handler) featureOn(c *gin.Context, key string) bool {
	on, err := h.features.Enabled(c.Request.Context(), key, clientPlatform(c))
	if err != nil {
		httpx.RespondError(c, httpx.Internal(err))
		return false
	}
	if !on {
		httpx.RespondError(c, errFeatureDisabled)
		return false
	}
	return true
}

// RequireFeature rejects the request with 403 feature_disabled when key is
// switched off for the client's platform.
func (h *Handler) RequireFeature(key string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !h.featureOn(c, key) {
			return
		}
		c.Next()
	}
}

// Features returns which features are on for a platform.
// Query: platform=web|app (or the X-Client-Platform header).
func (h *Handler) Features(c *gin.Context) {
	platform := models.Platform(c.DefaultQuery("platform", c.GetHeader(PlatformHeader)))
	if !platform.Valid() {
		httpx.RespondError(c, httpx.BadRequest("platform deve ser web ou app"))
		return
	}
	flags, err := h.features.ForPlatform(c.Request.Context(), platform)
	if err != nil {
		httpx.RespondError(c, httpx.Internal(err))
		return
	}
	c.Header("Cache-Control", "no-store")
	httpx.OK(c, flags)
}

func (h *Handler) AdminFeatures(c *gin.Context) {
	flags, err := h.features.List(c.Request.Context())
	if err != nil {
		httpx.RespondError(c, httpx.Internal(err))
		return
	}
	httpx.OK(c, flags)
}

func (h *Handler) AdminUpdateFeature(c *gin.Context) {
	var req dto.UpdateFeatureFlagRequest
	if !bindJSON(c, &req) {
		return
	}
	flag, err := h.features.Update(c.Request.Context(), middleware.CurrentUserID(c), c.Param("key"), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, flag)
}

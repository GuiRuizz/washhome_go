package handlers

import (
	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
)

func (h *Handler) ListAddresses(c *gin.Context) {
	addresses, err := h.address.List(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	out := make([]dto.Address, 0, len(addresses))
	for _, address := range addresses {
		out = append(out, dto.FromAddress(address))
	}
	httpx.OK(c, out)
}

func (h *Handler) GetAddress(c *gin.Context) {
	address, err := h.address.Get(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromAddress(*address))
}

func (h *Handler) CreateAddress(c *gin.Context) {
	var req dto.AddressRequest
	if !bindJSON(c, &req) {
		return
	}
	address, err := h.address.Create(c.Request.Context(), middleware.CurrentUserID(c), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, dto.FromAddress(*address))
}

func (h *Handler) UpdateAddress(c *gin.Context) {
	var req dto.AddressRequest
	if !bindJSON(c, &req) {
		return
	}
	address, err := h.address.Update(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromAddress(*address))
}

func (h *Handler) DeleteAddress(c *gin.Context) {
	if err := h.address.Delete(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id")); err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.NoContent(c)
}

// SuggestPlaces searches addresses of a country other than Brazil.
func (h *Handler) SuggestPlaces(c *gin.Context) {
	var req dto.PlaceSuggestRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		httpx.RespondError(c, httpx.ValidationError("busca de endereço inválida"))
		return
	}
	places, err := h.address.SuggestPlaces(c.Request.Context(), req, httpx.Language(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, places)
}

func (h *Handler) Place(c *gin.Context) {
	place, err := h.address.Place(c.Request.Context(), c.Param("id"), c.Query("session"), httpx.Language(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, place)
}

func (h *Handler) LookupCEP(c *gin.Context) {
	info, err := h.address.LookupCEP(c.Request.Context(), c.Param("cep"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, info)
}

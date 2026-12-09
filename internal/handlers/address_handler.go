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

func (h *Handler) LookupCEP(c *gin.Context) {
	info, err := h.address.LookupCEP(c.Request.Context(), c.Param("cep"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, info)
}

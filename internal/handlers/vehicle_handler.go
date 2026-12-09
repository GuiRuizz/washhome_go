package handlers

import (
	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
)

func (h *Handler) ListVehicles(c *gin.Context) {
	vehicles, err := h.vehicles.List(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	out := make([]dto.Vehicle, 0, len(vehicles))
	for _, vehicle := range vehicles {
		out = append(out, dto.FromVehicle(vehicle))
	}
	httpx.OK(c, out)
}

func (h *Handler) GetVehicle(c *gin.Context) {
	vehicle, err := h.vehicles.Get(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromVehicle(*vehicle))
}

func (h *Handler) CreateVehicle(c *gin.Context) {
	var req dto.VehicleRequest
	if !bindJSON(c, &req) {
		return
	}
	vehicle, err := h.vehicles.Create(c.Request.Context(), middleware.CurrentUserID(c), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, dto.FromVehicle(*vehicle))
}

func (h *Handler) UpdateVehicle(c *gin.Context) {
	var req dto.VehicleRequest
	if !bindJSON(c, &req) {
		return
	}
	vehicle, err := h.vehicles.Update(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromVehicle(*vehicle))
}

func (h *Handler) DeleteVehicle(c *gin.Context) {
	if err := h.vehicles.Delete(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id")); err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) SetPrimaryVehicle(c *gin.Context) {
	if err := h.vehicles.SetPrimary(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id")); err != nil {
		httpx.RespondError(c, err)
		return
	}
	vehicle, err := h.vehicles.Get(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromVehicle(*vehicle))
}

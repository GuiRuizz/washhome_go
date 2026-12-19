package handlers

import (
	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/services"
)

func (h *Handler) SetGoals(g *services.GoalService) { h.goals = g }

func (h *Handler) ProviderGoals(c *gin.Context) {
	out, err := h.goals.ForProvider(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) AdminGoals(c *gin.Context) {
	goals, err := h.goals.List(c.Request.Context())
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, goals)
}

func (h *Handler) AdminCreateGoal(c *gin.Context) {
	var in dto.GoalInput
	if !bindJSON(c, &in) {
		return
	}
	goal, err := h.goals.Create(c.Request.Context(), in)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, goal)
}

func (h *Handler) AdminUpdateGoal(c *gin.Context) {
	var in dto.GoalInput
	if !bindJSON(c, &in) {
		return
	}
	goal, err := h.goals.Update(c.Request.Context(), c.Param("id"), in)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, goal)
}

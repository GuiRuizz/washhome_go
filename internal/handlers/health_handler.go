package handlers

import (
	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/httpx"
)

func (h *Handler) Health(c *gin.Context) {
	httpx.OK(c, gin.H{"status": "ok", "environment": h.cfg.Env})
}

func (h *Handler) Ready(c *gin.Context) {
	sqlDB, err := h.db.DB()
	if err != nil {
		httpx.RespondError(c, httpx.Internal(err))
		return
	}
	if err := sqlDB.PingContext(c.Request.Context()); err != nil {
		httpx.RespondError(c, httpx.Wrap(err, 503, "database_unavailable", "banco de dados indisponível"))
		return
	}
	httpx.OK(c, gin.H{"status": "ready"})
}

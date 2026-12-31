package handlers

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
)

const maxStatsRange = 2 * 366 * 24 * time.Hour

// AdminStats returns order and revenue metrics.
// Query: from, to (YYYY-MM-DD, default last 30 days) and groupBy (day|week|month)
// and currency (default BRL).
func (h *Handler) AdminStats(c *gin.Context) {
	now := time.Now()
	to, err := parseDay(c.Query("to"), now)
	if err != nil {
		httpx.RespondError(c, httpx.BadRequest("to deve estar no formato YYYY-MM-DD"))
		return
	}
	from, err := parseDay(c.Query("from"), to.AddDate(0, 0, -29))
	if err != nil {
		httpx.RespondError(c, httpx.BadRequest("from deve estar no formato YYYY-MM-DD"))
		return
	}
	if from.After(to) {
		httpx.RespondError(c, httpx.BadRequest("from deve ser anterior a to"))
		return
	}
	if to.Sub(from) > maxStatsRange {
		httpx.RespondError(c, httpx.BadRequest("o período máximo é de 2 anos"))
		return
	}
	groupBy := c.DefaultQuery("groupBy", "day")
	if groupBy != "day" && groupBy != "week" && groupBy != "month" {
		httpx.RespondError(c, httpx.BadRequest("groupBy deve ser day, week ou month"))
		return
	}

	stats, err := h.admin.Stats(c.Request.Context(), from, to, groupBy, strings.ToUpper(c.DefaultQuery("currency", models.BaseCurrency)))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, stats)
}

func parseDay(raw string, fallback time.Time) (time.Time, error) {
	if raw == "" {
		return fallback, nil
	}
	return time.ParseInLocation("2006-01-02", raw, time.Local)
}

package handlers

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/models"
)

const maxDisputeUploadBytes = 40 << 20

// orderView adds the completion fields each role may see to an order response.
func (h *Handler) orderView(c *gin.Context, order *models.Order) (dto.Order, error) {
	out := h.present(c, *order)
	ctx := c.Request.Context()
	switch middleware.CurrentRole(c) {
	case models.RoleCustomer:
		if order.Status == models.FinalStage(order.Kind) {
			code, err := h.completion.EnsureCode(ctx, order)
			if err != nil {
				return out, err
			}
			out.CompletionCode = code
		}
	case models.RoleProvider, models.RoleAdmin:
		if order.Status == models.FinalStage(order.Kind) {
			left := models.MaxCompletionAttempts - order.CompletionAttempts
			if left < 0 {
				left = 0
			}
			out.CompletionAttemptsLeft = &left
		}
		dispute, err := h.completion.LatestDispute(ctx, order.ID)
		if err != nil {
			return out, err
		}
		if dispute != nil {
			d := dto.FromCompletionDispute(*dispute)
			out.CompletionDispute = &d
		}
	}
	return out, nil
}

func (h *Handler) respondOrder(c *gin.Context, status int, order *models.Order) {
	out, err := h.orderView(c, order)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Data(c, status, out)
}

func (h *Handler) CompleteOrder(c *gin.Context) {
	var req dto.CompleteOrderRequest
	if !bindJSON(c, &req) {
		return
	}
	order, err := h.completion.Complete(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), req.Code)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	h.respondOrder(c, http.StatusOK, order)
}

func (h *Handler) CreateCompletionDispute(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxDisputeUploadBytes)
	form, err := c.MultipartForm()
	if err != nil {
		httpx.RespondError(c, httpx.BadRequest("envie as fotos como multipart/form-data (até 40 MB no total)"))
		return
	}
	reason := ""
	if values := form.Value["reason"]; len(values) > 0 {
		reason = values[0]
	}
	dispute, err := h.completion.OpenDispute(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), reason, form.File["photos"])
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, dto.FromCompletionDispute(*dispute))
}

func (h *Handler) DisputePhoto(c *gin.Context) {
	index, err := strconv.Atoi(c.Param("index"))
	if err != nil {
		httpx.RespondError(c, httpx.NotFound("foto não encontrada"))
		return
	}
	obj, err := h.completion.Photo(c.Request.Context(), middleware.CurrentUserID(c), middleware.CurrentRole(c), c.Param("id"), index)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	serveObject(c, obj, "private, max-age=3600")
}

func (h *Handler) AdminListDisputes(c *gin.Context) {
	status := c.DefaultQuery("status", string(models.DisputePending))
	if status == "all" {
		status = ""
	}
	disputes, err := h.completion.ListDisputes(c.Request.Context(), status)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	out := make([]dto.CompletionDispute, len(disputes))
	for i, d := range disputes {
		out[i] = dto.FromCompletionDispute(d)
	}
	httpx.OK(c, out)
}

func (h *Handler) AdminApproveDispute(c *gin.Context) { h.reviewDispute(c, true) }
func (h *Handler) AdminRejectDispute(c *gin.Context)  { h.reviewDispute(c, false) }

func (h *Handler) reviewDispute(c *gin.Context, approve bool) {
	var req dto.ReviewDisputeRequest
	if c.Request.ContentLength > 0 && !bindJSON(c, &req) {
		return
	}
	dispute, err := h.completion.Review(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), approve, req.Note)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromCompletionDispute(*dispute))
}

// AddServicePhotos takes "before" photos from the customer or "after" photos
// from the Washer (multipart fields "photos" and "itemId", the car) and returns
// the updated order.
func (h *Handler) AddServicePhotos(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxDisputeUploadBytes)
	form, err := c.MultipartForm()
	if err != nil {
		httpx.RespondError(c, httpx.BadRequest("envie as fotos como multipart/form-data (até 40 MB no total)"))
		return
	}
	ctx, userID, role := c.Request.Context(), middleware.CurrentUserID(c), middleware.CurrentRole(c)
	itemID := ""
	if v := form.Value["itemId"]; len(v) > 0 {
		itemID = v[0]
	}
	if _, err := h.completion.AddPhotos(ctx, userID, role, c.Param("id"), itemID, form.File["photos"]); err != nil {
		httpx.RespondError(c, err)
		return
	}
	order, err := h.orders.Get(ctx, userID, role, c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	h.respondOrder(c, http.StatusCreated, order)
}

func (h *Handler) ServicePhoto(c *gin.Context) {
	obj, err := h.completion.ServicePhoto(c.Request.Context(), middleware.CurrentUserID(c), middleware.CurrentRole(c), c.Param("id"), c.Param("photoId"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	serveObject(c, obj, "private, max-age=86400, immutable")
}

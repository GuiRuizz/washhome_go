package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/models"
)

// present converts an order for the caller: Washers see their share instead
// of what the customer pays.
func (h *Handler) present(c *gin.Context, order models.Order) dto.Order {
	out := dto.FromOrder(order)
	if middleware.CurrentRole(c) == models.RoleProvider {
		out.ForWasher(order.TotalCents - h.payments.PlatformFee(order.TotalCents))
	}
	return out
}

func (h *Handler) toOrders(c *gin.Context, orders []models.Order) []dto.Order {
	out := make([]dto.Order, 0, len(orders))
	for _, order := range orders {
		out = append(out, h.present(c, order))
	}
	return out
}

func (h *Handler) ListOrders(c *gin.Context) {
	page, pageSize := httpx.Pagination(c)
	userID := middleware.CurrentUserID(c)
	status := c.Query("status")

	var (
		orders []models.Order
		total  int64
		err    error
	)
	if middleware.CurrentRole(c) == models.RoleProvider {
		orders, total, err = h.orders.ListForProvider(c.Request.Context(), userID, page, pageSize, status)
	} else {
		orders, total, err = h.orders.ListForCustomer(c.Request.Context(), userID, page, pageSize, status)
	}
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Paginated(c, h.toOrders(c, orders), httpx.NewMeta(page, pageSize, total))
}

func (h *Handler) AvailableOrders(c *gin.Context) {
	page, pageSize := httpx.Pagination(c)
	orders, total, err := h.orders.ListAvailable(c.Request.Context(), middleware.CurrentUserID(c), page, pageSize)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Paginated(c, h.toOrders(c, orders), httpx.NewMeta(page, pageSize, total))
}

func (h *Handler) GetOrder(c *gin.Context) {
	order, err := h.orders.Get(c.Request.Context(), middleware.CurrentUserID(c), middleware.CurrentRole(c), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	h.respondOrder(c, http.StatusOK, order)
}

func (h *Handler) CreateOrder(c *gin.Context) {
	var req dto.CreateOrderRequest
	if !bindJSON(c, &req) {
		return
	}
	if req.CouponCode != "" && !h.featureOn(c, models.FeatureCoupons) {
		return
	}
	var ok bool
	if req.IdempotencyKey, ok = idempotencyKey(c); !ok {
		return
	}
	order, err := h.orders.Create(c.Request.Context(), middleware.CurrentUserID(c), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, h.present(c, *order))
}

// QuoteOrderPrice prices an order in the country of its address, without creating it.
func (h *Handler) QuoteOrderPrice(c *gin.Context) {
	var req dto.OrderQuoteRequest
	if !bindJSON(c, &req) {
		return
	}
	if req.CouponCode != "" && !h.featureOn(c, models.FeatureCoupons) {
		return
	}
	quote, err := h.orders.Quote(c.Request.Context(), middleware.CurrentUserID(c), req)
	respond(c, quote, err)
}

func (h *Handler) CancelOrder(c *gin.Context) {
	var req dto.CancelOrderRequest
	if c.Request.ContentLength > 0 {
		if !bindJSON(c, &req) {
			return
		}
	}
	order, err := h.orders.Cancel(c.Request.Context(), middleware.CurrentUserID(c), middleware.CurrentRole(c), c.Param("id"), req.Reason)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, h.present(c, *order))
}

func (h *Handler) AcceptOrder(c *gin.Context) {
	order, err := h.orders.Accept(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, h.present(c, *order))
}

func (h *Handler) AdvanceOrder(c *gin.Context) {
	order, err := h.orders.Advance(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, h.present(c, *order))
}

func (h *Handler) UpdateOrderStatus(c *gin.Context) {
	var req dto.UpdateOrderStatusRequest
	if !bindJSON(c, &req) {
		return
	}
	order, err := h.orders.UpdateStatus(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), req.Status)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, h.present(c, *order))
}

func (h *Handler) UpdateOrderLocation(c *gin.Context) {
	var req dto.ProviderLocationRequest
	if !bindJSON(c, &req) {
		return
	}
	order, err := h.orders.UpdateLocation(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), req.Lat, req.Lng)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, h.present(c, *order))
}

func (h *Handler) CreateReview(c *gin.Context) {
	var req dto.ReviewRequest
	if !bindJSON(c, &req) {
		return
	}
	review, err := h.orders.AddReview(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, dto.Review{
		OrderID: review.OrderID,
		Rating:  review.Rating,
		Tags:    review.Tags,
		Comment: review.Comment,
	})
}

func (h *Handler) GetReview(c *gin.Context) {
	review, err := h.orders.GetReview(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.Review{
		OrderID: review.OrderID,
		Rating:  review.Rating,
		Tags:    review.Tags,
		Comment: review.Comment,
	})
}

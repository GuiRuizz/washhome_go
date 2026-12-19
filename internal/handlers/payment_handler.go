package handlers

import (
	"io"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/services"
)

func (h *Handler) CreatePaymentIntent(c *gin.Context) {
	order, err := h.orders.Get(c.Request.Context(), middleware.CurrentUserID(c), models.RoleCustomer, c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	var req dto.CreatePaymentIntentRequest
	if c.Request.ContentLength > 0 {
		if !bindJSON(c, &req) {
			return
		}
	}
	method := req.Method
	if method == "" {
		method = order.PaymentMethod
	}
	result, err := h.payments.CreateIntent(c.Request.Context(), order, method)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, h.paymentIntentResponse(result))
}

func (h *Handler) ConfirmPayment(c *gin.Context) {
	result, err := h.payments.ConfirmIntent(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, h.paymentIntentResponse(result))
}

func (h *Handler) GetOrderPayment(c *gin.Context) {
	// The payment shows the platform fee, which Washers never see.
	if middleware.CurrentRole(c) == models.RoleProvider {
		httpx.RespondError(c, httpx.Forbidden("acesso negado"))
		return
	}
	if _, err := h.orders.Get(c.Request.Context(), middleware.CurrentUserID(c), middleware.CurrentRole(c), c.Param("id")); err != nil {
		httpx.RespondError(c, err)
		return
	}
	payment, err := h.payments.SyncPayment(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromPayment(*payment))
}

func (h *Handler) StripeConfig(c *gin.Context) {
	httpx.OK(c, gin.H{
		"stripeEnabled":        h.cfg.StripeEnabled(),
		"stripePublishableKey": h.cfg.StripePublishableKey,
		"stripeCurrency":       h.cfg.StripeCurrency,
		"googleEnabled":        h.cfg.GoogleEnabled(),
		"paymentMethods":       []models.PaymentMethod{models.PaymentMethodPix, models.PaymentMethodCreditCard},
	})
}

func (h *Handler) StripeWebhook(c *gin.Context) {
	payload, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		httpx.RespondError(c, httpx.BadRequest("corpo do webhook inválido"))
		return
	}
	if err := h.payments.HandleWebhook(c.Request.Context(), payload, c.GetHeader("Stripe-Signature")); err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, gin.H{"received": true})
}

func (h *Handler) paymentIntentResponse(result *services.IntentResult) dto.PaymentIntentResponse {
	payment := dto.FromPayment(result.Payment)
	payment.NextAction = result.NextAction
	response := dto.PaymentIntentResponse{
		Payment:        payment,
		PublishableKey: h.cfg.StripePublishableKey,
	}
	if result.Intent != nil {
		response.PaymentIntentID = result.Intent.ID
		response.ClientSecret = result.Intent.ClientSecret
	}
	if response.ClientSecret == "" {
		response.ClientSecret = result.Payment.StripeClientSecret
	}
	return response
}

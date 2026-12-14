package handlers

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/models"
)

// SetPixKey sets or replaces the provider's Pix key (password required).
func (h *Handler) SetPixKey(c *gin.Context) {
	var req dto.PixKeyRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := h.wallet.SetPixKey(c.Request.Context(), middleware.CurrentUserID(c), req.KeyType, req.Key, req.Password); err != nil {
		httpx.RespondError(c, err)
		return
	}
	h.Wallet(c)
}

func (h *Handler) Wallet(c *gin.Context) {
	summary, err := h.wallet.Summary(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, summary)
}

// WalletPreview shows the fee and net amount of a withdrawal (?amountCents=).
func (h *Handler) WalletPreview(c *gin.Context) {
	amount, err := strconv.ParseInt(c.Query("amountCents"), 10, 64)
	if err != nil || amount < 1 || amount > 100000000 {
		httpx.RespondError(c, httpx.ValidationError("amountCents inválido"))
		return
	}
	preview, err := h.wallet.Preview(c.Request.Context(), middleware.CurrentUserID(c), amount)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, preview)
}

// RequestPayout withdraws to the Pix key; send an Idempotency-Key so a retried
// request doesn't withdraw twice.
func (h *Handler) RequestPayout(c *gin.Context) {
	var req dto.PayoutRequest
	if !bindJSON(c, &req) {
		return
	}
	key, ok := idempotencyKey(c)
	if !ok {
		return
	}
	payout, err := h.wallet.RequestPayout(c.Request.Context(), middleware.CurrentUserID(c), req.AmountCents, key)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, payout)
}

func (h *Handler) AdminListPayouts(c *gin.Context) {
	status := c.Query("status")
	switch models.PayoutStatus(status) {
	case "", models.PayoutPending, models.PayoutSent, models.PayoutFailed:
	default:
		httpx.RespondError(c, httpx.ValidationError("status inválido"))
		return
	}
	payouts, err := h.wallet.ListPayouts(c.Request.Context(), status)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, payouts)
}

// AdminSetPayoutStatus records the result of a Pix the admin made by hand.
func (h *Handler) AdminSetPayoutStatus(c *gin.Context) {
	var req dto.PayoutStatusRequest
	if !bindJSON(c, &req) {
		return
	}
	var (
		payout *models.WalletPayout
		err    error
	)
	if req.Status == models.PayoutSent {
		payout, err = h.wallet.MarkSent(c.Request.Context(), c.Param("id"), req.Ref)
	} else {
		if req.Reason == "" {
			req.Reason = "Falha no envio do Pix"
		}
		payout, err = h.wallet.MarkFailed(c.Request.Context(), c.Param("id"), req.Reason)
	}
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, payout)
}

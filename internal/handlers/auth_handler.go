package handlers

import (

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/i18n"
)

func (h *Handler) Register(c *gin.Context) {
	var req dto.RegisterRequest
	if !bindJSON(c, &req) {
		return
	}
	result, err := h.auth.Register(c.Request.Context(), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.Created(c, authResponse(result))
}

func (h *Handler) Login(c *gin.Context) {
	var req dto.LoginRequest
	if !bindJSON(c, &req) {
		return
	}
	result, err := h.auth.Login(c.Request.Context(), req)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, authResponse(result))
}

func (h *Handler) GoogleLogin(c *gin.Context) {
	var req dto.GoogleAuthRequest
	if !bindJSON(c, &req) {
		return
	}
	result, err := h.auth.LoginWithGoogle(c.Request.Context(), req.IDToken, req.Role)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, authResponse(result))
}

func (h *Handler) Refresh(c *gin.Context) {
	var req dto.RefreshRequest
	if !bindJSON(c, &req) {
		return
	}
	result, err := h.auth.Refresh(c.Request.Context(), req.RefreshToken)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, authResponse(result))
}

func (h *Handler) Logout(c *gin.Context) {
	var req dto.LogoutRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := h.auth.Logout(c.Request.Context(), req.RefreshToken); err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) ForgotPassword(c *gin.Context) {
	var req dto.ForgotPasswordRequest
	if !bindJSON(c, &req) {
		return
	}
	code, err := h.auth.ForgotPassword(i18n.WithLanguage(c.Request.Context(), httpx.Language(c)), req.Email)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	response := dto.ForgotPasswordResponse{
		Message: "se este e-mail estiver cadastrado, você receberá um código para redefinir a senha",
	}
	if !h.cfg.IsProduction() && !h.cfg.EmailEnabled() {
		response.ResetCode = code
	}
	httpx.OK(c, response)
}

func (h *Handler) ResetPassword(c *gin.Context) {
	var req dto.ResetPasswordRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := h.auth.ResetPassword(c.Request.Context(), req.Email, req.Code, req.NewPassword); err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, gin.H{"message": "senha redefinida com sucesso"})
}

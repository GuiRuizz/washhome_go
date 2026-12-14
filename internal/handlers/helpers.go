package handlers

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/services"
)

func bindJSON(c *gin.Context, target interface{}) bool {
	if err := c.ShouldBindJSON(target); err != nil {
		httpx.RespondError(c, httpx.ValidationError(validationMessage(err)))
		return false
	}
	return true
}

// idempotencyKey reads the optional Idempotency-Key header (a client-made id,
// e.g. a UUID, sent again on retries). It answers 422 itself when invalid.
func idempotencyKey(c *gin.Context) (string, bool) {
	key := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if len(key) > 64 {
		httpx.RespondError(c, httpx.ValidationError("Idempotency-Key deve ter até 64 caracteres"))
		return "", false
	}
	return key, true
}

func validationMessage(err error) string {
	var verr validator.ValidationErrors
	if !errors.As(err, &verr) || len(verr) == 0 {
		return "corpo da requisição inválido"
	}
	field := verr[0]
	name := field.Field()
	switch field.Tag() {
	case "required":
		return fmt.Sprintf("o campo %s é obrigatório", name)
	case "email":
		return fmt.Sprintf("o campo %s deve ser um e-mail válido", name)
	case "url":
		return fmt.Sprintf("o campo %s deve ser uma URL válida", name)
	case "min":
		return fmt.Sprintf("o campo %s deve ter no mínimo %s caracteres", name, field.Param())
	case "max":
		return fmt.Sprintf("o campo %s deve ter no máximo %s caracteres", name, field.Param())
	case "len":
		return fmt.Sprintf("o campo %s deve ter %s caracteres", name, field.Param())
	case "oneof":
		return fmt.Sprintf("o campo %s deve ser um de: %s", name, field.Param())
	case "gte":
		return fmt.Sprintf("o campo %s deve ser maior ou igual a %s", name, field.Param())
	case "lte":
		return fmt.Sprintf("o campo %s deve ser menor ou igual a %s", name, field.Param())
	default:
		return fmt.Sprintf("o campo %s é inválido", name)
	}
}

func authResponse(result *services.AuthResult) dto.AuthResponse {
	return dto.AuthResponse{
		User:         dto.FromUser(result.User),
		AccessToken:  result.AccessToken,
		RefreshToken: result.RefreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    result.ExpiresIn,
	}
}

package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/security"
)

const (
	ContextUserID = "auth.user_id"
	ContextRole   = "auth.role"
)

// Auth validates the Bearer access token and stores identity in the context.
func Auth(tokens *security.TokenManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		if header == "" {
			httpx.RespondError(c, httpx.Unauthorized("token de acesso ausente"))
			return
		}
		parts := strings.SplitN(header, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			httpx.RespondError(c, httpx.Unauthorized("cabeçalho Authorization inválido"))
			return
		}
		claims, err := tokens.ParseAccess(parts[1])
		if err != nil {
			httpx.RespondError(c, httpx.Unauthorized("token inválido ou expirado"))
			return
		}
		c.Set(ContextUserID, claims.Subject)
		c.Set(ContextRole, claims.Role)
		c.Next()
	}
}

// RequireRole rejects requests from users without one of the allowed roles.
func RequireRole(roles ...models.Role) gin.HandlerFunc {
	allowed := make(map[models.Role]struct{}, len(roles))
	for _, role := range roles {
		allowed[role] = struct{}{}
	}
	return func(c *gin.Context) {
		role := CurrentRole(c)
		if _, ok := allowed[role]; !ok {
			httpx.RespondError(c, httpx.Forbidden("você não tem permissão para acessar este recurso"))
			return
		}
		c.Next()
	}
}

func CurrentUserID(c *gin.Context) string {
	v, _ := c.Get(ContextUserID)
	id, _ := v.(string)
	return id
}

func CurrentRole(c *gin.Context) models.Role {
	v, _ := c.Get(ContextRole)
	role, _ := v.(models.Role)
	return role
}

func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID := c.GetHeader("X-Request-ID")
		if requestID == "" {
			requestID = newRequestID()
		}
		c.Set("request_id", requestID)
		c.Header("X-Request-ID", requestID)
		c.Next()
	}
}

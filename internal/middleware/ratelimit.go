package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/httpx"
	"golang.org/x/time/rate"
)

func newRequestID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(buf)
}

type visitor struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// RateLimit limits requests per client IP. It is intentionally in-memory; for
// multi-instance deployments use a shared store (Redis) instead.
func RateLimit(perMinute int) gin.HandlerFunc {
	type bucket struct {
		mu       sync.Mutex
		visitors map[string]*visitor
	}
	b := &bucket{visitors: make(map[string]*visitor)}
	limit := rate.Every(time.Minute / time.Duration(perMinute))

	return func(c *gin.Context) {
		ip := c.ClientIP()
		b.mu.Lock()
		v, ok := b.visitors[ip]
		if !ok {
			v = &visitor{limiter: rate.NewLimiter(limit, perMinute)}
			b.visitors[ip] = v
		}
		v.lastSeen = time.Now()
		allowed := v.limiter.Allow()
		if len(b.visitors) > 10_000 {
			for key, item := range b.visitors {
				if time.Since(item.lastSeen) > 10*time.Minute {
					delete(b.visitors, key)
				}
			}
		}
		b.mu.Unlock()

		if !allowed {
			c.Header("Retry-After", "60")
			httpx.RespondError(c, httpx.NewError(429, "rate_limited", "muitas requisições, tente novamente em instantes"))
			return
		}
		c.Next()
	}
}

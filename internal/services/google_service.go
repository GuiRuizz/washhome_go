package services

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/api/idtoken"
)

// GoogleIdentity is the subset of Google ID token claims we need.
type GoogleIdentity struct {
	Subject       string
	Email         string
	Name          string
	Picture       string
	EmailVerified bool
}

// VerifyGoogleIDToken validates a Google ID token against one of the allowed
// audiences (client IDs), returning its claims.
func VerifyGoogleIDToken(ctx context.Context, token string, audiences []string) (*GoogleIdentity, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("empty token")
	}
	if len(audiences) == 0 {
		return nil, errors.New("no google client id configured")
	}

	var lastErr error
	for _, audience := range audiences {
		payload, err := idtoken.Validate(ctx, token, audience)
		if err != nil {
			lastErr = err
			continue
		}
		identity := &GoogleIdentity{
			Subject:       stringClaim(payload.Claims, "sub"),
			Email:         stringClaim(payload.Claims, "email"),
			Name:          stringClaim(payload.Claims, "name"),
			Picture:       stringClaim(payload.Claims, "picture"),
			EmailVerified: boolClaim(payload.Claims, "email_verified"),
		}
		if identity.Email == "" {
			return nil, errors.New("google token has no email")
		}
		return identity, nil
	}
	if lastErr == nil {
		lastErr = errors.New("invalid google token")
	}
	return nil, lastErr
}

func stringClaim(claims map[string]interface{}, key string) string {
	if v, ok := claims[key].(string); ok {
		return v
	}
	return ""
}

func boolClaim(claims map[string]interface{}, key string) bool {
	switch v := claims[key].(type) {
	case bool:
		return v
	case string:
		return v == "true"
	default:
		return false
	}
}

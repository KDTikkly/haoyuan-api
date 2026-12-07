package middleware

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

const (
	JWTIssuer       = "haoyuan-api"
	MinJWTSecretLen = 32
	AdminTokenTTL   = 2 * time.Hour
)

// IssueAdminJWT signs a 2-hour HS256 JWT for the given admin username subject.
func IssueAdminJWT(secret, subject string, now time.Time) (string, int, error) {
	if len(secret) < MinJWTSecretLen {
		return "", 0, fmt.Errorf("jwt secret must be at least %d bytes", MinJWTSecretLen)
	}
	sub := strings.TrimSpace(subject)
	if sub == "" {
		sub = "haoyuan"
	}

	claims := jwt.RegisteredClaims{
		Issuer:    JWTIssuer,
		Subject:   sub,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(AdminTokenTTL)),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(secret))
	if err != nil {
		return "", 0, err
	}
	return signed, int(AdminTokenTTL.Seconds()), nil
}

// RequireAdminJWT enforces a valid HS256 Bearer JWT issued by haoyuan-api.
// Returns 503 if JWT_SECRET is unconfigured or shorter than 32 bytes.
func RequireAdminJWT(jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if len(jwtSecret) < MinJWTSecretLen {
			Error(c, http.StatusServiceUnavailable, "ADMIN_NOT_CONFIGURED", "admin authentication is not configured")
			c.Abort()
			return
		}

		authHeader := strings.TrimSpace(c.GetHeader("Authorization"))
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
			Error(c, http.StatusUnauthorized, "UNAUTHORIZED", "missing or malformed bearer token")
			c.Abort()
			return
		}

		rawToken := strings.TrimSpace(parts[1])
		claims := &jwt.RegisteredClaims{}
		token, err := jwt.ParseWithClaims(
			rawToken,
			claims,
			func(t *jwt.Token) (any, error) {
				if t.Method == nil || t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
					return nil, errors.New("unexpected signing method")
				}
				return []byte(jwtSecret), nil
			},
			jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
			jwt.WithIssuer(JWTIssuer),
			jwt.WithExpirationRequired(),
		)
		if err != nil || token == nil || !token.Valid {
			Error(c, http.StatusUnauthorized, "UNAUTHORIZED", "invalid or expired admin token")
			c.Abort()
			return
		}

		c.Set("admin_subject", claims.Subject)
		if claims.ExpiresAt != nil {
			c.Set("admin_expires_at", claims.ExpiresAt.Time.UTC().Format(time.RFC3339))
		}
		c.Next()
	}
}

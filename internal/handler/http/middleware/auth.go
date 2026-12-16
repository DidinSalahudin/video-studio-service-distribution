package middleware

import (
	"fmt"
	"strings"

	"github.com/DidinSalahudin/service-distribution/internal/handler/http/response"
	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

var exemptExactPaths = map[string]bool{
	"/health":        true,
	"/metrics":       true,
	"/api/v1/health": true,
}

func isExemptPath(path string) bool {
	if exemptExactPaths[path] {
		return true
	}
	if strings.HasPrefix(path, "/docs") || strings.HasPrefix(path, "/api/v1/docs") {
		return true
	}
	// OAuth callbacks from external platforms (Google, Meta, TikTok) redirect user's browser without Bearer token
	if strings.Contains(path, "/oauth/") && strings.HasSuffix(path, "/callback") {
		return true
	}
	return false
}

type JWTClaims struct {
	UserID      uuid.UUID `json:"user_id"`
	WorkspaceID uuid.UUID `json:"workspace_id"`
	Email       string    `json:"email"`
	Role        string    `json:"role"`
	jwt.RegisteredClaims
}

func NewAuthMiddleware(jwtSecret string) fiber.Handler {
	secretBytes := []byte(jwtSecret)

	return func(c *fiber.Ctx) error {
		if isExemptPath(c.Path()) {
			return c.Next()
		}

		authHeader := c.Get("Authorization")
		if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
			return response.JSONError(c, fiber.StatusUnauthorized, "UNAUTHORIZED", "missing or invalid authorization header")
		}

		tokenStr := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		token, err := jwt.ParseWithClaims(tokenStr, &JWTClaims{}, func(t *jwt.Token) (interface{}, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
			}
			return secretBytes, nil
		})

		if err != nil || !token.Valid {
			return response.JSONError(c, fiber.StatusUnauthorized, "UNAUTHORIZED", "invalid or expired access token")
		}

		claims, ok := token.Claims.(*JWTClaims)
		if !ok {
			return response.JSONError(c, fiber.StatusUnauthorized, "UNAUTHORIZED", "malformed token claims")
		}

		userID := claims.UserID
		if userID == uuid.Nil && claims.Subject != "" {
			if parsedID, err := uuid.Parse(claims.Subject); err == nil {
				userID = parsedID
			}
		}

		targetWorkspaceID := claims.WorkspaceID
		// Optional workspace override via X-Workspace-ID
		reqWorkspaceHeader := strings.TrimSpace(c.Get("X-Workspace-ID"))
		if reqWorkspaceHeader != "" {
			if reqWsID, err := uuid.Parse(reqWorkspaceHeader); err == nil && reqWsID != uuid.Nil {
				targetWorkspaceID = reqWsID
			}
		}

		c.Locals(CtxKeyUserID, userID)
		c.Locals(CtxKeyWorkspaceID, targetWorkspaceID)
		c.Locals(CtxKeyRole, claims.Role)
		c.Locals(CtxKeyUserEmail, claims.Email)

		return c.Next()
	}
}

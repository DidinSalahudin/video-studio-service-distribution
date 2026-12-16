package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/handler/http/middleware"
	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func generateTestJWT(secret string, userID, wsID uuid.UUID, email, role string) (string, error) {
	claims := middleware.JWTClaims{
		UserID:      userID,
		WorkspaceID: wsID,
		Email:       email,
		Role:        role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID.String(),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

func TestAuthMiddleware(t *testing.T) {
	jwtSecret := "test-secret-key-at-least-32-chars-long!"
	userID := uuid.New()
	wsID := uuid.New()

	app := fiber.New()
	app.Use(middleware.NewAuthMiddleware(jwtSecret))

	app.Get("/health", func(c *fiber.Ctx) error {
		return c.SendString("ok")
	})

	app.Get("/api/v1/protected", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"user_id":      middleware.UserID(c),
			"workspace_id": middleware.WorkspaceID(c),
			"email":        middleware.UserEmail(c),
		})
	})

	t.Run("exempt route allows access without token", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("protected route fails without token", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/protected", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	})

	t.Run("protected route succeeds with valid token", func(t *testing.T) {
		token, err := generateTestJWT(jwtSecret, userID, wsID, "user@test.com", "admin")
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/protected", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("workspace override via X-Workspace-ID header", func(t *testing.T) {
		overrideWsID := uuid.New()
		token, err := generateTestJWT(jwtSecret, userID, wsID, "user@test.com", "admin")
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/protected", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Workspace-ID", overrideWsID.String())

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})
}

func TestMemoryRateLimiter(t *testing.T) {
	app := fiber.New()
	limiter := middleware.NewMemoryRateLimiter(2, time.Minute)
	app.Use(limiter.Middleware())
	app.Get("/test", func(c *fiber.Ctx) error {
		return c.SendString("ok")
	})

	req1 := httptest.NewRequest(http.MethodGet, "/test", nil)
	resp1, _ := app.Test(req1)
	assert.Equal(t, http.StatusOK, resp1.StatusCode)

	req2 := httptest.NewRequest(http.MethodGet, "/test", nil)
	resp2, _ := app.Test(req2)
	assert.Equal(t, http.StatusOK, resp2.StatusCode)

	req3 := httptest.NewRequest(http.MethodGet, "/test", nil)
	resp3, _ := app.Test(req3)
	assert.Equal(t, http.StatusTooManyRequests, resp3.StatusCode)
}

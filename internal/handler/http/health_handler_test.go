package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	internalhttp "github.com/DidinSalahudin/service-distribution/internal/handler/http"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockDBPinger struct {
	err error
}

func (m *mockDBPinger) Ping(ctx context.Context) error {
	return m.err
}

type mockStorageChecker struct {
	err error
}

func (m *mockStorageChecker) HealthCheck(ctx context.Context) error {
	return m.err
}

func TestHealthHandler(t *testing.T) {
	app := fiber.New()

	t.Run("healthy status returns 200", func(t *testing.T) {
		h := internalhttp.NewHealthHandler(&mockDBPinger{err: nil}, &mockStorageChecker{err: nil})
		app.Get("/health", h.Check)

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var res struct {
			Status string `json:"status"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&res))
		assert.Equal(t, "healthy", res.Status)
	})

	t.Run("degraded status returns 503", func(t *testing.T) {
		app2 := fiber.New()
		h := internalhttp.NewHealthHandler(&mockDBPinger{err: errors.New("db down")}, &mockStorageChecker{err: nil})
		app2.Get("/health", h.Check)

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		resp, err := app2.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})
}

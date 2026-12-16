package http_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DidinSalahudin/service-distribution/internal/config"
	internalhttp "github.com/DidinSalahudin/service-distribution/internal/handler/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDistributionCORSPreflightAndTraceHeaders(t *testing.T) {
	cfg := &config.Config{}
	cfg.Security.JWTSecret = "test-secret-32-bytes-minimum-key!"
	app := internalhttp.BuildApp(internalhttp.AppDependencies{
		Config: cfg,
	})

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/publications", nil)
	req.Header.Set("Origin", "http://localhost:3001")
	req.Header.Set("Access-Control-Request-Method", "PATCH")
	req.Header.Set("Access-Control-Request-Headers", "Authorization, X-Workspace-ID, X-Trace-ID, X-Request-ID")

	resp, err := app.Test(req, 5000)
	require.NoError(t, err)
	assert.Contains(t, []int{http.StatusNoContent, http.StatusOK}, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Access-Control-Allow-Methods"), "PATCH")
	assert.Contains(t, resp.Header.Get("Access-Control-Allow-Headers"), "X-Trace-ID")
	assert.Contains(t, resp.Header.Get("Access-Control-Allow-Headers"), "X-Request-ID")
}

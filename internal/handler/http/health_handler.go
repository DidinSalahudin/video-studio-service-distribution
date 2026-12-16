package http

import (
	"context"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/handler/http/response"
	"github.com/gofiber/fiber/v2"
)

type DatabasePinger interface {
	Ping(ctx context.Context) error
}

type StorageHealthChecker interface {
	HealthCheck(ctx context.Context) error
}

type HealthHandler struct {
	db      DatabasePinger
	storage StorageHealthChecker
}

func NewHealthHandler(db DatabasePinger, storage StorageHealthChecker) *HealthHandler {
	return &HealthHandler{
		db:      db,
		storage: storage,
	}
}

func (h *HealthHandler) Check(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
	defer cancel()

	dbStatus := "up"
	isHealthy := true
	if h.db != nil {
		if err := h.db.Ping(ctx); err != nil {
			dbStatus = "down"
			isHealthy = false
		}
	}

	storageStatus := "up"
	if h.storage != nil {
		if err := h.storage.HealthCheck(ctx); err != nil {
			storageStatus = "down"
			isHealthy = false
		}
	}

	overallStatus := "healthy"
	httpCode := fiber.StatusOK
	if !isHealthy {
		overallStatus = "degraded"
		httpCode = fiber.StatusServiceUnavailable
	}

	return response.JSONSuccess(c, httpCode, fiber.Map{
		"status":    overallStatus,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"dependencies": fiber.Map{
			"database": fiber.Map{
				"status": dbStatus,
			},
			"storage": fiber.Map{
				"status": storageStatus,
			},
		},
	})
}

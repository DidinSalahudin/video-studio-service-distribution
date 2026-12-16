package http

import (
	"context"
	"errors"

	domainanalytics "github.com/DidinSalahudin/service-distribution/internal/domain/analytics"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/middleware"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/response"
	"github.com/DidinSalahudin/service-distribution/internal/services"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

type MetricsSyncExecutor interface {
	SyncWorkspace(ctx context.Context, workspaceID uuid.UUID, traceID string) (*services.SyncBatchReport, error)
	SyncPublication(ctx context.Context, workspaceID, publicationID uuid.UUID, traceID string) (*services.SyncBatchReport, error)
}

type AnalyticsHandler struct {
	repo        domainanalytics.Repository
	syncService MetricsSyncExecutor
}

func NewAnalyticsHandler(repo domainanalytics.Repository, syncService MetricsSyncExecutor) *AnalyticsHandler {
	return &AnalyticsHandler{
		repo:        repo,
		syncService: syncService,
	}
}

func (h *AnalyticsHandler) GetSummary(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}
	if h.repo == nil {
		return response.JSONError(c, fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "analytics repository not initialized")
	}

	rangeFilter := c.Query("range", "30d")
	platformFilter := c.Query("platform", "")
	summary, err := h.repo.GetSummaryByWorkspace(c.Context(), wsID, rangeFilter, platformFilter)
	if err != nil {
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": summary,
	})
}

func (h *AnalyticsHandler) SyncAll(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}
	if h.syncService == nil {
		return response.JSONError(c, fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "metrics sync service not initialized")
	}

	report, err := h.syncService.SyncWorkspace(c.Context(), wsID, middleware.TraceID(c))
	if err != nil {
		return response.JSONError(c, fiber.StatusInternalServerError, "SYNC_FAILED", err.Error())
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": report,
	})
}

func (h *AnalyticsHandler) SyncOne(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}
	if h.syncService == nil {
		return response.JSONError(c, fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "metrics sync service not initialized")
	}

	pubID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid publication id")
	}

	report, err := h.syncService.SyncPublication(c.Context(), wsID, pubID, middleware.TraceID(c))
	if err != nil {
		return response.JSONError(c, fiber.StatusInternalServerError, "SYNC_FAILED", err.Error())
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": report,
	})
}

func (h *AnalyticsHandler) GetByPublicationID(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}
	if h.repo == nil {
		return response.JSONError(c, fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "analytics repository not initialized")
	}

	pubID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid publication id")
	}

	detail, err := h.repo.GetByPublicationID(c.Context(), wsID, pubID)
	if err != nil {
		if errors.Is(err, publication.ErrPublicationNotFound) {
			return response.JSONError(c, fiber.StatusNotFound, "NOT_FOUND", "publication not found")
		}
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": detail,
	})
}

func (h *AnalyticsHandler) UpdateManualMetrics(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}
	if h.repo == nil {
		return response.JSONError(c, fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "analytics repository not initialized")
	}

	pubID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid publication id")
	}

	var req domainanalytics.ManualMetricsUpdateInput
	if err := c.BodyParser(&req); err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid request body")
	}
	if req.Views < 0 || req.Likes < 0 || req.Comments < 0 || req.Shares < 0 || req.Saves < 0 || req.WatchTimeSeconds < 0 {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "metric counts cannot be negative")
	}

	updated, err := h.repo.UpdateManualMetric(c.Context(), wsID, pubID, req)
	if err != nil {
		if errors.Is(err, publication.ErrTargetNotFound) {
			return response.JSONError(c, fiber.StatusNotFound, "NOT_FOUND", "publication target not found")
		}
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": updated,
	})
}

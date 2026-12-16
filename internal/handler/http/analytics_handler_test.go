package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	domainanalytics "github.com/DidinSalahudin/service-distribution/internal/domain/analytics"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	internalhttp "github.com/DidinSalahudin/service-distribution/internal/handler/http"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/middleware"
	"github.com/DidinSalahudin/service-distribution/internal/services"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockAnalyticsRepo struct {
	wsID          uuid.UUID
	pubID         uuid.UUID
	lastRange     string
	lastPlatform  string
	manualUpdated *domainanalytics.PublicationMetric
}

func (m *mockAnalyticsRepo) UpsertMetric(ctx context.Context, metric *domainanalytics.PublicationMetric) error {
	return nil
}

func (m *mockAnalyticsRepo) UpsertDailySnapshot(ctx context.Context, snap *domainanalytics.PublicationMetricsSnapshot) error {
	return nil
}

func (m *mockAnalyticsRepo) ListSyncableTargets(ctx context.Context, workspaceID uuid.UUID, publicationID *uuid.UUID, staleBefore *time.Time, limit int) ([]domainanalytics.SyncTargetRecord, error) {
	return nil, nil
}

func (m *mockAnalyticsRepo) GetSummaryByWorkspace(ctx context.Context, workspaceID uuid.UUID, rangeFilter, platformFilter string) (*domainanalytics.WorkspaceAnalyticsSummary, error) {
	m.lastRange = rangeFilter
	m.lastPlatform = platformFilter
	if workspaceID != m.wsID {
		return &domainanalytics.WorkspaceAnalyticsSummary{
			Range:             rangeFilter,
			Platform:          platformFilter,
			PlatformBreakdown: []domainanalytics.PlatformBreakdown{},
			DailyTrend:        []domainanalytics.DailySnapshotSummary{},
			Items:             []domainanalytics.PublicationTargetMetricItem{},
		}, nil
	}
	return &domainanalytics.WorkspaceAnalyticsSummary{
		Range:             rangeFilter,
		Platform:          platformFilter,
		TotalPublished:    3,
		SyncedCount:       3,
		TotalViews:        12500,
		TotalLikes:        620,
		TotalComments:     84,
		TotalShares:       42,
		AvgEngagementRate: 5.97,
		PlatformBreakdown: []domainanalytics.PlatformBreakdown{
			{Platform: "YOUTUBE", PublishedCount: 3, Views: 12500, Likes: 620, Comments: 84, Shares: 42, AvgEngagementRate: 5.97},
		},
		DailyTrend: []domainanalytics.DailySnapshotSummary{
			{Date: "2026-12-05", Views: 12500, Likes: 620, Comments: 84, Shares: 42, EngagementRate: 5.97},
		},
		Items: []domainanalytics.PublicationTargetMetricItem{
			{
				PublicationID:  m.pubID,
				TargetID:       uuid.New(),
				ClipID:         uuid.New(),
				Title:          "Top Clip",
				Platform:       "YOUTUBE",
				Views:          12500,
				Likes:          620,
				EngagementRate: 5.97,
				SyncStatus:     "SYNCED",
			},
		},
	}, nil
}

func (m *mockAnalyticsRepo) GetByPublicationID(ctx context.Context, workspaceID, publicationID uuid.UUID) (*domainanalytics.PublicationAnalyticsDetail, error) {
	if workspaceID != m.wsID || publicationID != m.pubID {
		return nil, publication.ErrPublicationNotFound
	}
	return &domainanalytics.PublicationAnalyticsDetail{
		PublicationID: publicationID,
		ClipID:        uuid.New(),
		Title:         "Detail Clip",
		Status:        "COMPLETED",
		Targets: []domainanalytics.PublicationTargetMetricItem{
			{
				PublicationID:  publicationID,
				TargetID:       uuid.New(),
				ClipID:         uuid.New(),
				Title:          "Detail Clip",
				Platform:       "YOUTUBE",
				Views:          4200,
				Likes:          210,
				EngagementRate: 5.0,
				SyncStatus:     "SYNCED",
			},
		},
		Snapshots: []domainanalytics.DailySnapshotSummary{},
	}, nil
}

func (m *mockAnalyticsRepo) UpdateManualMetric(ctx context.Context, workspaceID, publicationID uuid.UUID, input domainanalytics.ManualMetricsUpdateInput) (*domainanalytics.PublicationMetric, error) {
	if workspaceID != m.wsID || publicationID != m.pubID {
		return nil, publication.ErrTargetNotFound
	}
	m.manualUpdated = &domainanalytics.PublicationMetric{
		ID:                  uuid.New(),
		PublicationTargetID: uuid.New(),
		WorkspaceID:         workspaceID,
		Platform:            "TIKTOK",
		Views:               input.Views,
		Likes:               input.Likes,
		Comments:            input.Comments,
		Shares:              input.Shares,
		Saves:               input.Saves,
		WatchTimeSeconds:    input.WatchTimeSeconds,
		SyncStatus:          "MANUAL",
		IsManualOverride:    true,
	}
	return m.manualUpdated, nil
}

type mockSyncExecutor struct {
	wsID uuid.UUID
}

func (m *mockSyncExecutor) SyncWorkspace(ctx context.Context, workspaceID uuid.UUID, traceID string) (*services.SyncBatchReport, error) {
	return &services.SyncBatchReport{
		TotalTargets: 2,
		SyncedCount:  2,
		Results:      []services.SyncTargetItemResult{},
	}, nil
}

func (m *mockSyncExecutor) SyncPublication(ctx context.Context, workspaceID, publicationID uuid.UUID, traceID string) (*services.SyncBatchReport, error) {
	return &services.SyncBatchReport{
		TotalTargets: 1,
		SyncedCount:  1,
		Results:      []services.SyncTargetItemResult{{PublicationID: publicationID, SyncStatus: "SYNCED", Views: 900}},
	}, nil
}

func TestAnalyticsHandler(t *testing.T) {
	jwtSecret := "test-secret-at-least-32-bytes-long!"
	wsID := uuid.New()
	otherWSID := uuid.New()
	pubID := uuid.New()

	token := generateJWT(jwtSecret, wsID)
	otherToken := generateJWT(jwtSecret, otherWSID)

	repo := &mockAnalyticsRepo{wsID: wsID, pubID: pubID}
	syncExec := &mockSyncExecutor{wsID: wsID}
	analyticsHandler := internalhttp.NewAnalyticsHandler(repo, syncExec)

	app := fiber.New()
	api := app.Group("/api/v1")
	api.Use(middleware.NewAuthMiddleware(jwtSecret))
	// Register static routes BEFORE :id to verify zero route collision
	api.Get("/publications/analytics/summary", analyticsHandler.GetSummary)
	api.Post("/publications/sync-metrics", analyticsHandler.SyncAll)
	api.Get("/publications/:id", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusTeapot).SendString("caught by :id")
	})
	api.Post("/publications/:id/sync-metrics", analyticsHandler.SyncOne)
	api.Get("/publications/:id/analytics", analyticsHandler.GetByPublicationID)
	api.Patch("/publications/:id/metrics/manual", analyticsHandler.UpdateManualMetrics)

	t.Run("GET summary returns snake_case payload and is not caught by :id", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/publications/analytics/summary?range=7d&platform=YOUTUBE", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "7d", repo.lastRange)
		assert.Equal(t, "YOUTUBE", repo.lastPlatform)

		var parsed struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&parsed))
		assert.Equal(t, float64(12500), parsed.Data["total_views"])
		assert.Equal(t, float64(3), parsed.Data["total_published"])
	})

	t.Run("POST sync-metrics triggers workspace sync", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/sync-metrics", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var parsed struct {
			Data services.SyncBatchReport `json:"data"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&parsed))
		assert.Equal(t, 2, parsed.Data.SyncedCount)
	})

	t.Run("POST :id/sync-metrics triggers single publication sync", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/"+pubID.String()+"/sync-metrics", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("GET :id/analytics enforces workspace isolation", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/publications/"+pubID.String()+"/analytics", nil)
		req.Header.Set("Authorization", "Bearer "+otherToken)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})

	t.Run("PATCH :id/metrics/manual validates negative values and persists override", func(t *testing.T) {
		badPayload, _ := json.Marshal(map[string]any{"views": -10})
		badReq := httptest.NewRequest(http.MethodPatch, "/api/v1/publications/"+pubID.String()+"/metrics/manual", bytes.NewReader(badPayload))
		badReq.Header.Set("Authorization", "Bearer "+token)
		badReq.Header.Set("Content-Type", "application/json")

		badResp, err := app.Test(badReq)
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, badResp.StatusCode)

		goodPayload, _ := json.Marshal(map[string]any{
			"platform": "TIKTOK",
			"views":    8500,
			"likes":    500,
			"comments": 30,
			"shares":   25,
		})
		goodReq := httptest.NewRequest(http.MethodPatch, "/api/v1/publications/"+pubID.String()+"/metrics/manual", bytes.NewReader(goodPayload))
		goodReq.Header.Set("Authorization", "Bearer "+token)
		goodReq.Header.Set("Content-Type", "application/json")

		goodResp, err := app.Test(goodReq)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, goodResp.StatusCode)
		require.NotNil(t, repo.manualUpdated)
		assert.True(t, repo.manualUpdated.IsManualOverride)
		assert.Equal(t, int64(8500), repo.manualUpdated.Views)
	})
}

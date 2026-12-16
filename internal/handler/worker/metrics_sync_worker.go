package worker

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/pkg/activitylog"
	"github.com/DidinSalahudin/service-distribution/internal/services"
	"github.com/google/uuid"
)

type MetricsSyncRunner interface {
	SyncStale(ctx context.Context, staleAfter time.Duration, limit int) (*services.SyncBatchReport, error)
}

type MetricsSyncWorker struct {
	syncSvc    MetricsSyncRunner
	shipper    *activitylog.Shipper
	logger     *slog.Logger
	staleAfter time.Duration
	batchLimit int
}

func NewMetricsSyncWorker(
	syncSvc MetricsSyncRunner,
	shipper *activitylog.Shipper,
	logger *slog.Logger,
	staleAfter time.Duration,
	batchLimit int,
) *MetricsSyncWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if staleAfter <= 0 {
		staleAfter = 6 * time.Hour
	}
	if batchLimit <= 0 {
		batchLimit = 50
	}
	return &MetricsSyncWorker{
		syncSvc:    syncSvc,
		shipper:    shipper,
		logger:     logger,
		staleAfter: staleAfter,
		batchLimit: batchLimit,
	}
}

func (w *MetricsSyncWorker) SyncOnce(ctx context.Context) (*services.SyncBatchReport, error) {
	if w == nil || w.syncSvc == nil {
		return nil, nil
	}
	started := time.Now()
	traceID := uuid.NewString()

	report, err := w.syncSvc.SyncStale(ctx, w.staleAfter, w.batchLimit)
	durMs := int(time.Since(started).Milliseconds())
	if err != nil {
		w.logger.Error("periodic metrics sync failed", slog.String("error", err.Error()))
		if w.shipper != nil {
			w.shipper.Emit(activitylog.ActivityEvent{
				TraceID:        traceID,
				ServiceName:    "service-distribution",
				Feature:        "distribution",
				Action:         "worker.metrics_sync",
				Stage:          "analytics_metrics_sync",
				Level:          "ERROR",
				Status:         "FAILED",
				DurationMs:     &durMs,
				Message:        "Periodic metrics sync failed",
				ErrorCode:      "PERIODIC_METRICS_SYNC_FAILED",
				ErrorDetail:    err.Error(),
				SourceLocation: "service-distribution/internal/handler/worker/metrics_sync_worker.go:SyncOnce",
			})
		}
		return nil, err
	}

	if report != nil && report.TotalTargets > 0 {
		w.logger.Info("periodic metrics sync completed",
			slog.Int("total", report.TotalTargets),
			slog.Int("synced", report.SyncedCount),
			slog.Int("unsupported", report.UnsupportedCount),
			slog.Int("failed", report.FailedCount),
		)
		if w.shipper != nil {
			level := "INFO"
			status := "SUCCESS"
			if report.FailedCount > 0 && report.SyncedCount == 0 {
				level = "ERROR"
				status = "FAILED"
			} else if report.FailedCount > 0 {
				level = "WARN"
			}
			w.shipper.Emit(activitylog.ActivityEvent{
				TraceID:        traceID,
				ServiceName:    "service-distribution",
				Feature:        "distribution",
				Action:         "worker.metrics_sync",
				Stage:          "analytics_metrics_sync",
				Level:          level,
				Status:         status,
				DurationMs:     &durMs,
				Message:        fmt.Sprintf("Periodic sync: %d synced, %d unsupported, %d failed", report.SyncedCount, report.UnsupportedCount, report.FailedCount),
				SourceLocation: "service-distribution/internal/handler/worker/metrics_sync_worker.go:SyncOnce",
				Metadata: map[string]any{
					"total_targets":     report.TotalTargets,
					"synced_count":      report.SyncedCount,
					"unsupported_count": report.UnsupportedCount,
					"failed_count":      report.FailedCount,
				},
			})
		}
	}

	return report, nil
}

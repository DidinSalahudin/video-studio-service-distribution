package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	adapteranalytics "github.com/DidinSalahudin/service-distribution/internal/adapters/analytics"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	domainanalytics "github.com/DidinSalahudin/service-distribution/internal/domain/analytics"
	domainpub "github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/pkg/activitylog"
	"github.com/google/uuid"
)

type MetricsAccountStore interface {
	GetAccountByID(ctx context.Context, workspaceID, id uuid.UUID) (*account.SocialAccount, error)
	UpdateTokens(ctx context.Context, id uuid.UUID, accessTokenEnc, refreshTokenEnc []byte, expiresAt *time.Time) error
}

type TokenRefresherRegistry interface {
	Get(platform account.Platform) (domainpub.Publisher, error)
}

type SyncTargetItemResult struct {
	TargetID       uuid.UUID `json:"target_id"`
	PublicationID  uuid.UUID `json:"publication_id"`
	Platform       string    `json:"platform"`
	PlatformPostID string    `json:"platform_post_id"`
	SyncStatus     string    `json:"sync_status"`
	Views          int64     `json:"views"`
	Error          string    `json:"error,omitempty"`
}

type SyncBatchReport struct {
	TotalTargets     int                    `json:"total_targets"`
	SyncedCount      int                    `json:"synced_count"`
	UnsupportedCount int                    `json:"unsupported_count"`
	FailedCount      int                    `json:"failed_count"`
	Results          []SyncTargetItemResult `json:"results"`
}

type MetricsSyncService struct {
	metricsRepo    domainanalytics.Repository
	accountRepo    MetricsAccountStore
	vault          *crypto.Vault
	tokenRefreshers TokenRefresherRegistry
	fetchers       *adapteranalytics.FetcherRegistry
	shipper        *activitylog.Shipper
	logger         *slog.Logger
	nowFn          func() time.Time
}

func NewMetricsSyncService(
	metricsRepo domainanalytics.Repository,
	accountRepo MetricsAccountStore,
	vault *crypto.Vault,
	tokenRefreshers TokenRefresherRegistry,
	fetchers *adapteranalytics.FetcherRegistry,
	shipper *activitylog.Shipper,
	logger *slog.Logger,
) *MetricsSyncService {
	if logger == nil {
		logger = slog.Default()
	}
	if fetchers == nil {
		fetchers = adapteranalytics.NewFetcherRegistry(nil)
	}
	return &MetricsSyncService{
		metricsRepo:     metricsRepo,
		accountRepo:     accountRepo,
		vault:           vault,
		tokenRefreshers: tokenRefreshers,
		fetchers:        fetchers,
		shipper:         shipper,
		logger:          logger,
		nowFn:           func() time.Time { return time.Now().UTC() },
	}
}

func (s *MetricsSyncService) WithNowFunc(fn func() time.Time) *MetricsSyncService {
	if fn != nil {
		s.nowFn = fn
	}
	return s
}

func (s *MetricsSyncService) SyncWorkspace(ctx context.Context, workspaceID uuid.UUID, traceID string) (*SyncBatchReport, error) {
	targets, err := s.metricsRepo.ListSyncableTargets(ctx, workspaceID, nil, nil, 100)
	if err != nil {
		return nil, err
	}
	return s.syncTargets(ctx, targets, traceID), nil
}

func (s *MetricsSyncService) SyncPublication(ctx context.Context, workspaceID, publicationID uuid.UUID, traceID string) (*SyncBatchReport, error) {
	targets, err := s.metricsRepo.ListSyncableTargets(ctx, workspaceID, &publicationID, nil, 50)
	if err != nil {
		return nil, err
	}
	return s.syncTargets(ctx, targets, traceID), nil
}

func (s *MetricsSyncService) SyncStale(ctx context.Context, staleAfter time.Duration, limit int) (*SyncBatchReport, error) {
	cutoff := s.nowFn().Add(-staleAfter)
	targets, err := s.metricsRepo.ListSyncableTargets(ctx, uuid.Nil, nil, &cutoff, limit)
	if err != nil {
		return nil, err
	}
	return s.syncTargets(ctx, targets, uuid.NewString()), nil
}

func (s *MetricsSyncService) syncTargets(ctx context.Context, targets []domainanalytics.SyncTargetRecord, traceID string) *SyncBatchReport {
	report := &SyncBatchReport{
		TotalTargets: len(targets),
		Results:      make([]SyncTargetItemResult, 0, len(targets)),
	}
	if strings.TrimSpace(traceID) == "" {
		traceID = uuid.NewString()
	}

	for _, rec := range targets {
		res := s.syncSingleTarget(ctx, rec, traceID)
		report.Results = append(report.Results, res)
		switch res.SyncStatus {
		case adapteranalytics.SyncStatusSynced:
			report.SyncedCount++
		case adapteranalytics.SyncStatusUnsupportedScope:
			report.UnsupportedCount++
		default:
			report.FailedCount++
		}
	}
	return report
}

func (s *MetricsSyncService) syncSingleTarget(ctx context.Context, rec domainanalytics.SyncTargetRecord, traceID string) SyncTargetItemResult {
	started := time.Now()
	platform := account.Platform(strings.ToUpper(strings.TrimSpace(rec.Platform)))
	out := SyncTargetItemResult{
		TargetID:       rec.TargetID,
		PublicationID:  rec.PublicationID,
		Platform:       string(platform),
		PlatformPostID: rec.PlatformPostID,
	}

	fetcher, err := s.fetchers.Get(platform)
	if err != nil {
		out.SyncStatus = adapteranalytics.SyncStatusUnsupportedScope
		out.Error = err.Error()
		s.recordSyncError(ctx, rec, traceID, started, "METRICS_FETCHER_MISSING", err)
		return out
	}

	acc, err := s.accountRepo.GetAccountByID(ctx, rec.WorkspaceID, rec.SocialAccountID)
	if err != nil {
		out.SyncStatus = adapteranalytics.SyncStatusError
		out.Error = err.Error()
		s.recordSyncError(ctx, rec, traceID, started, "SOCIAL_ACCOUNT_NOT_FOUND", err)
		return out
	}

	var accessToken string
	if s.vault != nil && len(acc.AccessTokenEnc) > 0 {
		accessToken, err = s.vault.Decrypt(acc.AccessTokenEnc)
		if err != nil {
			out.SyncStatus = adapteranalytics.SyncStatusError
			out.Error = "decrypt access token failed"
			s.recordSyncError(ctx, rec, traceID, started, "TOKEN_DECRYPT_FAILED", err)
			return out
		}
	}

	// Proactive refresh when token expires within 2 minutes
	now := s.nowFn()
	if s.vault != nil && s.tokenRefreshers != nil && acc.TokenExpiresAt != nil && now.Add(2*time.Minute).After(*acc.TokenExpiresAt) && len(acc.RefreshTokenEnc) > 0 {
		if refreshedTok, refErr := s.refreshAccountToken(ctx, acc, platform); refErr != nil {
			s.emitSyncLog(rec, traceID, "WARN", "FAILED", "OAUTH_TOKEN_REFRESH_FAILED", started, refErr.Error())
		} else if refreshedTok != "" {
			accessToken = refreshedTok
		}
	}

	metricsRes, err := fetcher.FetchMetrics(ctx, accessToken, rec.PlatformPostID)
	if err != nil {
		errCode := classifyMetricsErrorCode(err)
		out.SyncStatus = adapteranalytics.SyncStatusError
		out.Error = err.Error()
		s.recordSyncError(ctx, rec, traceID, started, errCode, err)
		return out
	}

	if metricsRes.SyncStatus == adapteranalytics.SyncStatusUnsupportedScope {
		errPtr := &metricsRes.SyncError
		if strings.TrimSpace(metricsRes.SyncError) == "" {
			errPtr = nil
		}
		rawBytes, _ := json.Marshal(metricsRes.RawJSON)
		_ = s.metricsRepo.UpsertMetric(ctx, &domainanalytics.PublicationMetric{
			PublicationTargetID: rec.TargetID,
			WorkspaceID:         rec.WorkspaceID,
			Platform:            string(platform),
			SyncStatus:          adapteranalytics.SyncStatusUnsupportedScope,
			SyncError:           errPtr,
			LastSyncedAt:        &now,
			RawMetricsJSON:      rawBytes,
		})
		out.SyncStatus = adapteranalytics.SyncStatusUnsupportedScope
		out.Error = metricsRes.SyncError
		s.emitSyncLog(rec, traceID, "INFO", "SUCCESS", "", started, "Platform analytics scope unavailable; marked UNSUPPORTED_SCOPE")
		return out
	}

	rawBytes, _ := json.Marshal(metricsRes.RawJSON)
	metric := &domainanalytics.PublicationMetric{
		PublicationTargetID:    rec.TargetID,
		WorkspaceID:            rec.WorkspaceID,
		Platform:               string(platform),
		Views:                  metricsRes.Views,
		Likes:                  metricsRes.Likes,
		Comments:               metricsRes.Comments,
		Shares:                 metricsRes.Shares,
		Saves:                  metricsRes.Saves,
		WatchTimeSeconds:       metricsRes.WatchTimeSeconds,
		AvgViewDurationSeconds: metricsRes.AvgViewDurationSec,
		CTRPercent:             metricsRes.CTRPercent,
		EngagementRate:         metricsRes.EngagementRate,
		SyncStatus:             adapteranalytics.SyncStatusSynced,
		SyncError:              nil,
		IsManualOverride:       false,
		LastSyncedAt:           &now,
		RawMetricsJSON:         rawBytes,
	}
	if err := s.metricsRepo.UpsertMetric(ctx, metric); err != nil {
		out.SyncStatus = adapteranalytics.SyncStatusError
		out.Error = err.Error()
		s.recordSyncError(ctx, rec, traceID, started, "METRICS_DB_UPSERT_FAILED", err)
		return out
	}

	_ = s.metricsRepo.UpsertDailySnapshot(ctx, &domainanalytics.PublicationMetricsSnapshot{
		PublicationTargetID: rec.TargetID,
		WorkspaceID:         rec.WorkspaceID,
		SnapshotDate:        now,
		Views:               metricsRes.Views,
		Likes:               metricsRes.Likes,
		Comments:            metricsRes.Comments,
		Shares:              metricsRes.Shares,
		EngagementRate:      metricsRes.EngagementRate,
	})

	out.SyncStatus = adapteranalytics.SyncStatusSynced
	out.Views = metricsRes.Views
	s.emitSyncLog(rec, traceID, "INFO", "SUCCESS", "", started, fmt.Sprintf("Synced %s metrics (views=%d)", platform, metricsRes.Views))
	return out
}

func (s *MetricsSyncService) refreshAccountToken(ctx context.Context, acc *account.SocialAccount, platform account.Platform) (string, error) {
	refresher, err := s.tokenRefreshers.Get(platform)
	if err != nil {
		return "", err
	}
	refreshTok, err := s.vault.Decrypt(acc.RefreshTokenEnc)
	if err != nil {
		return "", err
	}
	res, err := refresher.RefreshToken(ctx, refreshTok)
	if err != nil {
		return "", err
	}
	newAccessEnc, err := s.vault.Encrypt(res.AccessToken)
	if err != nil {
		return "", err
	}
	newRefreshEnc := acc.RefreshTokenEnc
	if res.RefreshToken != "" {
		if enc, encErr := s.vault.Encrypt(res.RefreshToken); encErr == nil {
			newRefreshEnc = enc
		}
	}
	exp := s.nowFn().Add(res.ExpiresIn)
	if err := s.accountRepo.UpdateTokens(ctx, acc.ID, newAccessEnc, newRefreshEnc, &exp); err != nil {
		return "", err
	}
	return res.AccessToken, nil
}

func (s *MetricsSyncService) recordSyncError(
	ctx context.Context,
	rec domainanalytics.SyncTargetRecord,
	traceID string,
	started time.Time,
	errCode string,
	err error,
) {
	msg := err.Error()
	now := s.nowFn()
	_ = s.metricsRepo.UpsertMetric(ctx, &domainanalytics.PublicationMetric{
		PublicationTargetID: rec.TargetID,
		WorkspaceID:         rec.WorkspaceID,
		Platform:            strings.ToUpper(strings.TrimSpace(rec.Platform)),
		SyncStatus:          adapteranalytics.SyncStatusError,
		SyncError:           &msg,
		LastSyncedAt:        &now,
	})
	s.emitSyncLog(rec, traceID, "ERROR", "FAILED", errCode, started, msg)
}

func (s *MetricsSyncService) emitSyncLog(
	rec domainanalytics.SyncTargetRecord,
	traceID string,
	level string,
	status string,
	errCode string,
	started time.Time,
	msg string,
) {
	if s.shipper == nil {
		return
	}
	durMs := int(time.Since(started).Milliseconds())
	wsID := rec.WorkspaceID
	s.shipper.Emit(activitylog.ActivityEvent{
		TraceID:        traceID,
		WorkspaceID:    &wsID,
		ServiceName:    "service-distribution",
		Feature:        "distribution",
		Action:         "publication.metrics_sync",
		Stage:          "analytics_metrics_sync",
		ResourceType:   "publication",
		ResourceID:     rec.PublicationID.String(),
		Level:          level,
		Status:         status,
		DurationMs:     &durMs,
		Message:        msg,
		ErrorCode:      errCode,
		ErrorDetail:    msg,
		SourceLocation: "service-distribution/internal/services/metrics_sync.go:syncSingleTarget",
		Metadata: map[string]any{
			"publication_target_id": rec.TargetID.String(),
			"platform":              rec.Platform,
			"platform_post_id":      rec.PlatformPostID,
		},
	})
}

func classifyMetricsErrorCode(err error) string {
	switch {
	case errors.Is(err, adapteranalytics.ErrUnauthorized):
		return "OAUTH_TOKEN_EXPIRED"
	case errors.Is(err, adapteranalytics.ErrQuotaExceeded):
		return "YOUTUBE_QUOTA_EXCEEDED"
	case errors.Is(err, adapteranalytics.ErrVideoNotFound):
		return "PLATFORM_POST_NOT_FOUND"
	default:
		return "METRICS_SYNC_FAILED"
	}
}

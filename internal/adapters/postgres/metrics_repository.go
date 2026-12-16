package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	adapteranalytics "github.com/DidinSalahudin/service-distribution/internal/adapters/analytics"
	domainanalytics "github.com/DidinSalahudin/service-distribution/internal/domain/analytics"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type MetricsRepository struct {
	pool *pgxpool.Pool
}

func NewMetricsRepository(pool *pgxpool.Pool) *MetricsRepository {
	return &MetricsRepository{pool: pool}
}

func (r *MetricsRepository) UpsertMetric(ctx context.Context, m *domainanalytics.PublicationMetric) error {
	if len(m.RawMetricsJSON) == 0 {
		m.RawMetricsJSON = json.RawMessage(`{}`)
	}
	if m.SyncStatus == "" {
		m.SyncStatus = adapteranalytics.SyncStatusPending
	}
	now := time.Now().UTC()
	if m.CreatedAt.IsZero() {
		m.CreatedAt = now
	}
	m.UpdatedAt = now

	query := `
		INSERT INTO publication_metrics (
			publication_target_id, workspace_id, platform,
			views, likes, comments, shares, saves,
			watch_time_seconds, avg_view_duration_seconds, ctr_percent, engagement_rate,
			sync_status, sync_error, is_manual_override, last_synced_at, raw_metrics_json,
			created_at, updated_at
		) VALUES (
			$1, $2, $3,
			$4, $5, $6, $7, $8,
			$9, $10, $11, $12,
			$13, $14, $15, $16, $17,
			$18, $19
		)
		ON CONFLICT (publication_target_id) DO UPDATE SET
			views = CASE
				WHEN EXCLUDED.sync_status = 'MANUAL' THEN EXCLUDED.views
				WHEN publication_metrics.is_manual_override AND EXCLUDED.sync_status <> 'SYNCED' THEN publication_metrics.views
				ELSE EXCLUDED.views
			END,
			likes = CASE
				WHEN EXCLUDED.sync_status = 'MANUAL' THEN EXCLUDED.likes
				WHEN publication_metrics.is_manual_override AND EXCLUDED.sync_status <> 'SYNCED' THEN publication_metrics.likes
				ELSE EXCLUDED.likes
			END,
			comments = CASE
				WHEN EXCLUDED.sync_status = 'MANUAL' THEN EXCLUDED.comments
				WHEN publication_metrics.is_manual_override AND EXCLUDED.sync_status <> 'SYNCED' THEN publication_metrics.comments
				ELSE EXCLUDED.comments
			END,
			shares = CASE
				WHEN EXCLUDED.sync_status = 'MANUAL' THEN EXCLUDED.shares
				WHEN publication_metrics.is_manual_override AND EXCLUDED.sync_status <> 'SYNCED' THEN publication_metrics.shares
				ELSE EXCLUDED.shares
			END,
			saves = CASE
				WHEN EXCLUDED.sync_status = 'MANUAL' THEN EXCLUDED.saves
				WHEN publication_metrics.is_manual_override AND EXCLUDED.sync_status <> 'SYNCED' THEN publication_metrics.saves
				ELSE EXCLUDED.saves
			END,
			watch_time_seconds = CASE
				WHEN EXCLUDED.sync_status = 'MANUAL' THEN EXCLUDED.watch_time_seconds
				WHEN publication_metrics.is_manual_override AND EXCLUDED.sync_status <> 'SYNCED' THEN publication_metrics.watch_time_seconds
				ELSE EXCLUDED.watch_time_seconds
			END,
			avg_view_duration_seconds = CASE
				WHEN EXCLUDED.sync_status = 'MANUAL' THEN EXCLUDED.avg_view_duration_seconds
				WHEN publication_metrics.is_manual_override AND EXCLUDED.sync_status <> 'SYNCED' THEN publication_metrics.avg_view_duration_seconds
				ELSE EXCLUDED.avg_view_duration_seconds
			END,
			ctr_percent = COALESCE(EXCLUDED.ctr_percent, publication_metrics.ctr_percent),
			engagement_rate = CASE
				WHEN EXCLUDED.sync_status = 'MANUAL' THEN EXCLUDED.engagement_rate
				WHEN publication_metrics.is_manual_override AND EXCLUDED.sync_status <> 'SYNCED' THEN publication_metrics.engagement_rate
				ELSE EXCLUDED.engagement_rate
			END,
			sync_status = CASE
				WHEN publication_metrics.is_manual_override AND EXCLUDED.sync_status NOT IN ('MANUAL', 'SYNCED') THEN publication_metrics.sync_status
				ELSE EXCLUDED.sync_status
			END,
			sync_error = EXCLUDED.sync_error,
			is_manual_override = CASE
				WHEN EXCLUDED.sync_status = 'MANUAL' THEN TRUE
				WHEN EXCLUDED.sync_status = 'SYNCED' THEN FALSE
				ELSE publication_metrics.is_manual_override
			END,
			last_synced_at = COALESCE(EXCLUDED.last_synced_at, publication_metrics.last_synced_at),
			raw_metrics_json = EXCLUDED.raw_metrics_json,
			updated_at = NOW()
		RETURNING id, created_at, updated_at
	`
	err := r.pool.QueryRow(ctx, query,
		m.PublicationTargetID, m.WorkspaceID, m.Platform,
		m.Views, m.Likes, m.Comments, m.Shares, m.Saves,
		m.WatchTimeSeconds, m.AvgViewDurationSeconds, m.CTRPercent, m.EngagementRate,
		m.SyncStatus, m.SyncError, m.IsManualOverride, m.LastSyncedAt, m.RawMetricsJSON,
		m.CreatedAt, m.UpdatedAt,
	).Scan(&m.ID, &m.CreatedAt, &m.UpdatedAt)
	if err != nil {
		return fmt.Errorf("upsert publication metric: %w", err)
	}
	return nil
}

func (r *MetricsRepository) UpsertDailySnapshot(ctx context.Context, s *domainanalytics.PublicationMetricsSnapshot) error {
	dateOnly := s.SnapshotDate.UTC().Truncate(24 * time.Hour)
	query := `
		INSERT INTO publication_metrics_snapshots (
			publication_target_id, workspace_id, snapshot_date,
			views, likes, comments, shares, engagement_rate
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (publication_target_id, snapshot_date) DO UPDATE SET
			views = EXCLUDED.views,
			likes = EXCLUDED.likes,
			comments = EXCLUDED.comments,
			shares = EXCLUDED.shares,
			engagement_rate = EXCLUDED.engagement_rate
		RETURNING id, created_at
	`
	err := r.pool.QueryRow(ctx, query,
		s.PublicationTargetID, s.WorkspaceID, dateOnly,
		s.Views, s.Likes, s.Comments, s.Shares, s.EngagementRate,
	).Scan(&s.ID, &s.CreatedAt)
	if err != nil {
		return fmt.Errorf("upsert daily metrics snapshot: %w", err)
	}
	s.SnapshotDate = dateOnly
	return nil
}

func (r *MetricsRepository) ListSyncableTargets(
	ctx context.Context,
	workspaceID uuid.UUID,
	publicationID *uuid.UUID,
	staleBefore *time.Time,
	limit int,
) ([]domainanalytics.SyncTargetRecord, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	query := `
		SELECT
			pt.id,
			pt.publication_id,
			p.workspace_id,
			p.clip_id,
			pt.social_account_id,
			pt.platform,
			COALESCE(pt.platform_post_id, '')
		FROM publication_targets pt
		JOIN publications p ON p.id = pt.publication_id
		LEFT JOIN publication_metrics pm ON pm.publication_target_id = pt.id
		WHERE pt.status = 'PUBLISHED'
		  AND COALESCE(pt.platform_post_id, '') <> ''
	`
	args := []any{}
	idx := 1

	if workspaceID != uuid.Nil {
		query += fmt.Sprintf(" AND p.workspace_id = $%d", idx)
		args = append(args, workspaceID)
		idx++
	}
	if publicationID != nil && *publicationID != uuid.Nil {
		query += fmt.Sprintf(" AND p.id = $%d", idx)
		args = append(args, *publicationID)
		idx++
	}
	if staleBefore != nil {
		query += fmt.Sprintf(" AND (pm.last_synced_at IS NULL OR pm.last_synced_at < $%d)", idx)
		args = append(args, *staleBefore)
		idx++
	}

	query += fmt.Sprintf(" ORDER BY pm.last_synced_at ASC NULLS FIRST, pt.published_at DESC LIMIT $%d", idx)
	args = append(args, limit)

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list syncable targets: %w", err)
	}
	defer rows.Close()

	var items []domainanalytics.SyncTargetRecord
	for rows.Next() {
		var rec domainanalytics.SyncTargetRecord
		if err := rows.Scan(
			&rec.TargetID,
			&rec.PublicationID,
			&rec.WorkspaceID,
			&rec.ClipID,
			&rec.SocialAccountID,
			&rec.Platform,
			&rec.PlatformPostID,
		); err != nil {
			return nil, fmt.Errorf("scan syncable target: %w", err)
		}
		items = append(items, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate syncable targets: %w", err)
	}
	return items, nil
}

func resolveRangeStart(rangeFilter string) (string, *time.Time) {
	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(rangeFilter)) {
	case "7d":
		t := now.AddDate(0, 0, -7)
		return "7d", &t
	case "30d":
		t := now.AddDate(0, 0, -30)
		return "30d", &t
	default:
		return "all", nil
	}
}

func (r *MetricsRepository) GetSummaryByWorkspace(
	ctx context.Context,
	workspaceID uuid.UUID,
	rangeFilter, platformFilter string,
) (*domainanalytics.WorkspaceAnalyticsSummary, error) {
	normRange, rangeStart := resolveRangeStart(rangeFilter)
	normPlatform := strings.ToUpper(strings.TrimSpace(platformFilter))

	summary := &domainanalytics.WorkspaceAnalyticsSummary{
		Range:             normRange,
		Platform:          normPlatform,
		PlatformBreakdown: []domainanalytics.PlatformBreakdown{},
		DailyTrend:        []domainanalytics.DailySnapshotSummary{},
		Items:             []domainanalytics.PublicationTargetMetricItem{},
	}

	query := `
		SELECT
			p.id,
			pt.id,
			p.clip_id,
			p.title,
			pt.platform,
			pt.platform_post_id,
			pt.platform_post_url,
			pt.published_at,
			COALESCE(pm.views, 0),
			COALESCE(pm.likes, 0),
			COALESCE(pm.comments, 0),
			COALESCE(pm.shares, 0),
			COALESCE(pm.saves, 0),
			COALESCE(pm.watch_time_seconds, 0),
			COALESCE(pm.avg_view_duration_seconds, 0),
			pm.ctr_percent,
			COALESCE(pm.engagement_rate, 0),
			COALESCE(pm.sync_status, 'PENDING'),
			pm.sync_error,
			COALESCE(pm.is_manual_override, FALSE),
			pm.last_synced_at
		FROM publications p
		JOIN publication_targets pt ON pt.publication_id = p.id
		LEFT JOIN publication_metrics pm ON pm.publication_target_id = pt.id
		WHERE p.workspace_id = $1
		  AND pt.status = 'PUBLISHED'
	`
	args := []any{workspaceID}
	idx := 2
	if normPlatform != "" && normPlatform != "ALL" {
		query += fmt.Sprintf(" AND UPPER(pt.platform) = $%d", idx)
		args = append(args, normPlatform)
		idx++
	}
	if rangeStart != nil {
		query += fmt.Sprintf(" AND COALESCE(pt.published_at, p.created_at) >= $%d", idx)
		args = append(args, *rangeStart)
		idx++
	}
	query += " ORDER BY COALESCE(pm.views, 0) DESC, pt.published_at DESC NULLS LAST"

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("get workspace analytics summary: %w", err)
	}
	defer rows.Close()

	platformMap := make(map[string]*domainanalytics.PlatformBreakdown)
	var engSum float64
	for rows.Next() {
		var item domainanalytics.PublicationTargetMetricItem
		if err := rows.Scan(
			&item.PublicationID,
			&item.TargetID,
			&item.ClipID,
			&item.Title,
			&item.Platform,
			&item.PlatformPostID,
			&item.PlatformPostURL,
			&item.PublishedAt,
			&item.Views,
			&item.Likes,
			&item.Comments,
			&item.Shares,
			&item.Saves,
			&item.WatchTimeSeconds,
			&item.AvgViewDurationSeconds,
			&item.CTRPercent,
			&item.EngagementRate,
			&item.SyncStatus,
			&item.SyncError,
			&item.IsManualOverride,
			&item.LastSyncedAt,
		); err != nil {
			return nil, fmt.Errorf("scan workspace analytics item: %w", err)
		}

		summary.Items = append(summary.Items, item)
		summary.TotalPublished++
		if item.SyncStatus == adapteranalytics.SyncStatusSynced || item.SyncStatus == adapteranalytics.SyncStatusManual {
			summary.SyncedCount++
		}
		summary.TotalViews += item.Views
		summary.TotalLikes += item.Likes
		summary.TotalComments += item.Comments
		summary.TotalShares += item.Shares
		summary.TotalSaves += item.Saves
		engSum += item.EngagementRate

		if item.LastSyncedAt != nil && (summary.LastSyncedAt == nil || item.LastSyncedAt.After(*summary.LastSyncedAt)) {
			ts := *item.LastSyncedAt
			summary.LastSyncedAt = &ts
		}

		pb, exists := platformMap[item.Platform]
		if !exists {
			pb = &domainanalytics.PlatformBreakdown{Platform: item.Platform}
			platformMap[item.Platform] = pb
		}
		pb.PublishedCount++
		pb.Views += item.Views
		pb.Likes += item.Likes
		pb.Comments += item.Comments
		pb.Shares += item.Shares
		pb.AvgEngagementRate += item.EngagementRate
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workspace analytics summary: %w", err)
	}

	if summary.TotalPublished > 0 {
		summary.AvgEngagementRate = math.Round((engSum/float64(summary.TotalPublished))*100) / 100
	}
	for _, pb := range platformMap {
		if pb.PublishedCount > 0 {
			pb.AvgEngagementRate = math.Round((pb.AvgEngagementRate/float64(pb.PublishedCount))*100) / 100
		}
		summary.PlatformBreakdown = append(summary.PlatformBreakdown, *pb)
	}

	// Daily snapshot trend
	trendQuery := `
		SELECT
			s.snapshot_date,
			SUM(s.views),
			SUM(s.likes),
			SUM(s.comments),
			SUM(s.shares)
		FROM publication_metrics_snapshots s
		JOIN publication_targets pt ON pt.id = s.publication_target_id
		WHERE s.workspace_id = $1
	`
	trendArgs := []any{workspaceID}
	tIdx := 2
	if normPlatform != "" && normPlatform != "ALL" {
		trendQuery += fmt.Sprintf(" AND UPPER(pt.platform) = $%d", tIdx)
		trendArgs = append(trendArgs, normPlatform)
		tIdx++
	}
	if rangeStart != nil {
		trendQuery += fmt.Sprintf(" AND s.snapshot_date >= $%d", tIdx)
		trendArgs = append(trendArgs, rangeStart.Format("2006-01-02"))
		tIdx++
	}
	trendQuery += " GROUP BY s.snapshot_date ORDER BY s.snapshot_date ASC LIMIT 90"

	tRows, err := r.pool.Query(ctx, trendQuery, trendArgs...)
	if err == nil {
		defer tRows.Close()
		for tRows.Next() {
			var dt time.Time
			var views, likes, comments, shares int64
			if scanErr := tRows.Scan(&dt, &views, &likes, &comments, &shares); scanErr == nil {
				summary.DailyTrend = append(summary.DailyTrend, domainanalytics.DailySnapshotSummary{
					Date:           dt.Format("2006-01-02"),
					Views:          views,
					Likes:          likes,
					Comments:       comments,
					Shares:         shares,
					EngagementRate: adapteranalytics.ComputeEngagementRate(views, likes, comments, shares),
				})
			}
		}
	}

	return summary, nil
}

func (r *MetricsRepository) GetByPublicationID(
	ctx context.Context,
	workspaceID, publicationID uuid.UUID,
) (*domainanalytics.PublicationAnalyticsDetail, error) {
	var pubTitle, pubStatus string
	var clipID uuid.UUID
	err := r.pool.QueryRow(ctx,
		`SELECT clip_id, title, status FROM publications WHERE workspace_id = $1 AND id = $2`,
		workspaceID, publicationID,
	).Scan(&clipID, &pubTitle, &pubStatus)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, publication.ErrPublicationNotFound
		}
		return nil, fmt.Errorf("get publication for analytics: %w", err)
	}

	detail := &domainanalytics.PublicationAnalyticsDetail{
		PublicationID: publicationID,
		ClipID:        clipID,
		Title:         pubTitle,
		Status:        pubStatus,
		Targets:       []domainanalytics.PublicationTargetMetricItem{},
		Snapshots:     []domainanalytics.DailySnapshotSummary{},
	}

	rows, err := r.pool.Query(ctx, `
		SELECT
			pt.id,
			pt.platform,
			pt.platform_post_id,
			pt.platform_post_url,
			pt.published_at,
			COALESCE(pm.views, 0),
			COALESCE(pm.likes, 0),
			COALESCE(pm.comments, 0),
			COALESCE(pm.shares, 0),
			COALESCE(pm.saves, 0),
			COALESCE(pm.watch_time_seconds, 0),
			COALESCE(pm.avg_view_duration_seconds, 0),
			pm.ctr_percent,
			COALESCE(pm.engagement_rate, 0),
			COALESCE(pm.sync_status, 'PENDING'),
			pm.sync_error,
			COALESCE(pm.is_manual_override, FALSE),
			pm.last_synced_at
		FROM publication_targets pt
		LEFT JOIN publication_metrics pm ON pm.publication_target_id = pt.id
		WHERE pt.publication_id = $1
		ORDER BY pt.created_at ASC
	`, publicationID)
	if err != nil {
		return nil, fmt.Errorf("list publication target analytics: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		item := domainanalytics.PublicationTargetMetricItem{
			PublicationID: publicationID,
			ClipID:        clipID,
			Title:         pubTitle,
		}
		if err := rows.Scan(
			&item.TargetID,
			&item.Platform,
			&item.PlatformPostID,
			&item.PlatformPostURL,
			&item.PublishedAt,
			&item.Views,
			&item.Likes,
			&item.Comments,
			&item.Shares,
			&item.Saves,
			&item.WatchTimeSeconds,
			&item.AvgViewDurationSeconds,
			&item.CTRPercent,
			&item.EngagementRate,
			&item.SyncStatus,
			&item.SyncError,
			&item.IsManualOverride,
			&item.LastSyncedAt,
		); err != nil {
			return nil, fmt.Errorf("scan publication target metric: %w", err)
		}
		detail.Targets = append(detail.Targets, item)
	}

	snapRows, err := r.pool.Query(ctx, `
		SELECT
			s.snapshot_date,
			SUM(s.views),
			SUM(s.likes),
			SUM(s.comments),
			SUM(s.shares)
		FROM publication_metrics_snapshots s
		JOIN publication_targets pt ON pt.id = s.publication_target_id
		WHERE pt.publication_id = $1 AND s.workspace_id = $2
		GROUP BY s.snapshot_date
		ORDER BY s.snapshot_date ASC
	`, publicationID, workspaceID)
	if err == nil {
		defer snapRows.Close()
		for snapRows.Next() {
			var dt time.Time
			var views, likes, comments, shares int64
			if scanErr := snapRows.Scan(&dt, &views, &likes, &comments, &shares); scanErr == nil {
				detail.Snapshots = append(detail.Snapshots, domainanalytics.DailySnapshotSummary{
					Date:           dt.Format("2006-01-02"),
					Views:          views,
					Likes:          likes,
					Comments:       comments,
					Shares:         shares,
					EngagementRate: adapteranalytics.ComputeEngagementRate(views, likes, comments, shares),
				})
			}
		}
	}

	return detail, nil
}

func (r *MetricsRepository) UpdateManualMetric(
	ctx context.Context,
	workspaceID, publicationID uuid.UUID,
	input domainanalytics.ManualMetricsUpdateInput,
) (*domainanalytics.PublicationMetric, error) {
	var targetID uuid.UUID
	var platform string

	var query string
	var args []any
	if input.PublicationTargetID != nil && *input.PublicationTargetID != uuid.Nil {
		query = `
			SELECT pt.id, pt.platform
			FROM publication_targets pt
			JOIN publications p ON p.id = pt.publication_id
			WHERE p.workspace_id = $1 AND p.id = $2 AND pt.id = $3
		`
		args = []any{workspaceID, publicationID, *input.PublicationTargetID}
	} else if strings.TrimSpace(input.Platform) != "" {
		query = `
			SELECT pt.id, pt.platform
			FROM publication_targets pt
			JOIN publications p ON p.id = pt.publication_id
			WHERE p.workspace_id = $1 AND p.id = $2 AND UPPER(pt.platform) = UPPER($3)
			ORDER BY pt.created_at ASC
			LIMIT 1
		`
		args = []any{workspaceID, publicationID, strings.TrimSpace(input.Platform)}
	} else {
		query = `
			SELECT pt.id, pt.platform
			FROM publication_targets pt
			JOIN publications p ON p.id = pt.publication_id
			WHERE p.workspace_id = $1 AND p.id = $2
			ORDER BY pt.created_at ASC
			LIMIT 1
		`
		args = []any{workspaceID, publicationID}
	}

	err := r.pool.QueryRow(ctx, query, args...).Scan(&targetID, &platform)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, publication.ErrTargetNotFound
		}
		return nil, fmt.Errorf("lookup target for manual metric override: %w", err)
	}

	now := time.Now().UTC()
	engRate := adapteranalytics.ComputeEngagementRate(input.Views, input.Likes, input.Comments, input.Shares)
	rawJSON, _ := json.Marshal(map[string]any{
		"source":     "manual_override",
		"updated_at": now.Format(time.RFC3339),
	})

	metric := &domainanalytics.PublicationMetric{
		PublicationTargetID:    targetID,
		WorkspaceID:            workspaceID,
		Platform:               platform,
		Views:                  input.Views,
		Likes:                  input.Likes,
		Comments:               input.Comments,
		Shares:                 input.Shares,
		Saves:                  input.Saves,
		WatchTimeSeconds:       input.WatchTimeSeconds,
		AvgViewDurationSeconds: input.AvgViewDurationSeconds,
		CTRPercent:             input.CTRPercent,
		EngagementRate:         engRate,
		SyncStatus:             adapteranalytics.SyncStatusManual,
		SyncError:              nil,
		IsManualOverride:       true,
		LastSyncedAt:           &now,
		RawMetricsJSON:         rawJSON,
	}
	if err := r.UpsertMetric(ctx, metric); err != nil {
		return nil, err
	}

	_ = r.UpsertDailySnapshot(ctx, &domainanalytics.PublicationMetricsSnapshot{
		PublicationTargetID: targetID,
		WorkspaceID:         workspaceID,
		SnapshotDate:        now,
		Views:               input.Views,
		Likes:               input.Likes,
		Comments:            input.Comments,
		Shares:              input.Shares,
		EngagementRate:      engRate,
	})

	return metric, nil
}

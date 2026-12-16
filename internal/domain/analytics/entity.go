package analytics

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type PublicationMetric struct {
	ID                     uuid.UUID       `json:"id"`
	PublicationTargetID    uuid.UUID       `json:"publication_target_id"`
	WorkspaceID            uuid.UUID       `json:"workspace_id"`
	Platform               string          `json:"platform"`
	Views                  int64           `json:"views"`
	Likes                  int64           `json:"likes"`
	Comments               int64           `json:"comments"`
	Shares                 int64           `json:"shares"`
	Saves                  int64           `json:"saves"`
	WatchTimeSeconds       int64           `json:"watch_time_seconds"`
	AvgViewDurationSeconds float64         `json:"avg_view_duration_seconds"`
	CTRPercent             *float64        `json:"ctr_percent,omitempty"`
	EngagementRate         float64         `json:"engagement_rate"`
	SyncStatus             string          `json:"sync_status"`
	SyncError              *string         `json:"sync_error,omitempty"`
	IsManualOverride       bool            `json:"is_manual_override"`
	LastSyncedAt           *time.Time      `json:"last_synced_at,omitempty"`
	RawMetricsJSON         json.RawMessage `json:"raw_metrics_json,omitempty"`
	CreatedAt              time.Time       `json:"created_at"`
	UpdatedAt              time.Time       `json:"updated_at"`
}

type PublicationMetricsSnapshot struct {
	ID                  uuid.UUID `json:"id"`
	PublicationTargetID uuid.UUID `json:"publication_target_id"`
	WorkspaceID         uuid.UUID `json:"workspace_id"`
	SnapshotDate        time.Time `json:"snapshot_date"`
	Views               int64     `json:"views"`
	Likes               int64     `json:"likes"`
	Comments            int64     `json:"comments"`
	Shares              int64     `json:"shares"`
	EngagementRate      float64   `json:"engagement_rate"`
	CreatedAt           time.Time `json:"created_at"`
}

type SyncTargetRecord struct {
	TargetID        uuid.UUID
	PublicationID   uuid.UUID
	WorkspaceID     uuid.UUID
	ClipID          uuid.UUID
	SocialAccountID uuid.UUID
	Platform        string
	PlatformPostID  string
}

type PlatformBreakdown struct {
	Platform          string  `json:"platform"`
	PublishedCount    int     `json:"published_count"`
	Views             int64   `json:"views"`
	Likes             int64   `json:"likes"`
	Comments          int64   `json:"comments"`
	Shares            int64   `json:"shares"`
	AvgEngagementRate float64 `json:"avg_engagement_rate"`
}

type DailySnapshotSummary struct {
	Date           string  `json:"date"`
	Views          int64   `json:"views"`
	Likes          int64   `json:"likes"`
	Comments       int64   `json:"comments"`
	Shares         int64   `json:"shares"`
	EngagementRate float64 `json:"engagement_rate"`
}

type PublicationTargetMetricItem struct {
	PublicationID          uuid.UUID  `json:"publication_id"`
	TargetID               uuid.UUID  `json:"target_id"`
	ClipID                 uuid.UUID  `json:"clip_id"`
	Title                  string     `json:"title"`
	Platform               string     `json:"platform"`
	PlatformPostID         *string    `json:"platform_post_id,omitempty"`
	PlatformPostURL        *string    `json:"platform_post_url,omitempty"`
	PublishedAt            *time.Time `json:"published_at,omitempty"`
	Views                  int64      `json:"views"`
	Likes                  int64      `json:"likes"`
	Comments               int64      `json:"comments"`
	Shares                 int64      `json:"shares"`
	Saves                  int64      `json:"saves"`
	WatchTimeSeconds       int64      `json:"watch_time_seconds"`
	AvgViewDurationSeconds float64    `json:"avg_view_duration_seconds"`
	CTRPercent             *float64   `json:"ctr_percent,omitempty"`
	EngagementRate         float64    `json:"engagement_rate"`
	SyncStatus             string     `json:"sync_status"`
	SyncError              *string    `json:"sync_error,omitempty"`
	IsManualOverride       bool       `json:"is_manual_override"`
	LastSyncedAt           *time.Time `json:"last_synced_at,omitempty"`
}

type WorkspaceAnalyticsSummary struct {
	Range              string                        `json:"range"`
	Platform           string                        `json:"platform"`
	TotalPublished     int                           `json:"total_published"`
	SyncedCount        int                           `json:"synced_count"`
	TotalViews         int64                         `json:"total_views"`
	TotalLikes         int64                         `json:"total_likes"`
	TotalComments      int64                         `json:"total_comments"`
	TotalShares        int64                         `json:"total_shares"`
	TotalSaves         int64                         `json:"total_saves"`
	AvgEngagementRate  float64                       `json:"avg_engagement_rate"`
	LastSyncedAt       *time.Time                    `json:"last_synced_at,omitempty"`
	PlatformBreakdown  []PlatformBreakdown           `json:"platform_breakdown"`
	DailyTrend         []DailySnapshotSummary        `json:"daily_trend"`
	Items              []PublicationTargetMetricItem `json:"items"`
}

type PublicationAnalyticsDetail struct {
	PublicationID uuid.UUID                     `json:"publication_id"`
	ClipID        uuid.UUID                     `json:"clip_id"`
	Title         string                        `json:"title"`
	Status        string                        `json:"status"`
	Targets       []PublicationTargetMetricItem `json:"targets"`
	Snapshots     []DailySnapshotSummary        `json:"snapshots"`
}

type ManualMetricsUpdateInput struct {
	PublicationTargetID    *uuid.UUID `json:"publication_target_id,omitempty"`
	Platform               string     `json:"platform,omitempty"`
	Views                  int64      `json:"views"`
	Likes                  int64      `json:"likes"`
	Comments               int64      `json:"comments"`
	Shares                 int64      `json:"shares"`
	Saves                  int64      `json:"saves"`
	WatchTimeSeconds       int64      `json:"watch_time_seconds"`
	AvgViewDurationSeconds float64    `json:"avg_view_duration_seconds"`
	CTRPercent             *float64   `json:"ctr_percent,omitempty"`
}

type Repository interface {
	UpsertMetric(ctx context.Context, m *PublicationMetric) error
	UpsertDailySnapshot(ctx context.Context, s *PublicationMetricsSnapshot) error
	ListSyncableTargets(ctx context.Context, workspaceID uuid.UUID, publicationID *uuid.UUID, staleBefore *time.Time, limit int) ([]SyncTargetRecord, error)
	GetSummaryByWorkspace(ctx context.Context, workspaceID uuid.UUID, rangeFilter, platformFilter string) (*WorkspaceAnalyticsSummary, error)
	GetByPublicationID(ctx context.Context, workspaceID, publicationID uuid.UUID) (*PublicationAnalyticsDetail, error)
	UpdateManualMetric(ctx context.Context, workspaceID, publicationID uuid.UUID, input ManualMetricsUpdateInput) (*PublicationMetric, error)
}

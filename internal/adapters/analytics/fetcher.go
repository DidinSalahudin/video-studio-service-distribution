package analytics

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sync"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
)

const (
	SyncStatusSynced           = "SYNCED"
	SyncStatusPending          = "PENDING"
	SyncStatusUnsupportedScope = "UNSUPPORTED_SCOPE"
	SyncStatusManual           = "MANUAL"
	SyncStatusError            = "ERROR"
)

var (
	ErrUnauthorized  = errors.New("platform metrics: unauthorized or expired token")
	ErrQuotaExceeded = errors.New("platform metrics: api quota exceeded")
	ErrVideoNotFound = errors.New("platform metrics: video not found on platform")
	ErrUpstreamAPI   = errors.New("platform metrics: upstream api error")
)

type MetricsResult struct {
	Views              int64          `json:"views"`
	Likes              int64          `json:"likes"`
	Comments           int64          `json:"comments"`
	Shares             int64          `json:"shares"`
	Saves              int64          `json:"saves"`
	WatchTimeSeconds   int64          `json:"watch_time_seconds"`
	AvgViewDurationSec float64        `json:"avg_view_duration_seconds"`
	CTRPercent         *float64       `json:"ctr_percent,omitempty"`
	EngagementRate     float64        `json:"engagement_rate"`
	SyncStatus         string         `json:"sync_status"`
	SyncError          string         `json:"sync_error,omitempty"`
	RawJSON            map[string]any `json:"raw_metrics_json,omitempty"`
}

type PlatformMetricsFetcher interface {
	FetchMetrics(ctx context.Context, accessToken, platformPostID string) (*MetricsResult, error)
}

// ComputeEngagementRate calculates round(((likes + comments + shares) / views) * 100, 2).
func ComputeEngagementRate(views, likes, comments, shares int64) float64 {
	if views <= 0 {
		return 0
	}
	rate := (float64(likes+comments+shares) / float64(views)) * 100.0
	return math.Round(rate*100) / 100
}

type FetcherRegistry struct {
	mu       sync.RWMutex
	fetchers map[account.Platform]PlatformMetricsFetcher
}

func NewFetcherRegistry(httpClient *http.Client) *FetcherRegistry {
	reg := &FetcherRegistry{
		fetchers: make(map[account.Platform]PlatformMetricsFetcher),
	}
	reg.Register(account.PlatformYouTube, NewYouTubeMetricsFetcher("", httpClient))
	reg.Register(account.PlatformTikTok, NewFallbackMetricsFetcher(account.PlatformTikTok))
	reg.Register(account.PlatformInstagram, NewFallbackMetricsFetcher(account.PlatformInstagram))
	reg.Register(account.PlatformFacebook, NewFallbackMetricsFetcher(account.PlatformFacebook))
	return reg
}

func (r *FetcherRegistry) Register(platform account.Platform, fetcher PlatformMetricsFetcher) {
	if fetcher == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fetchers[platform] = fetcher
}

func (r *FetcherRegistry) Get(platform account.Platform) (PlatformMetricsFetcher, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	f, ok := r.fetchers[platform]
	if !ok {
		return nil, fmt.Errorf("no metrics fetcher registered for platform: %s", platform)
	}
	return f, nil
}

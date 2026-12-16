package analytics

import (
	"context"
	"fmt"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
)

// FallbackMetricsFetcher returns a clean UNSUPPORTED_SCOPE result for platforms whose
// official analytics API scope is not yet enabled.
type FallbackMetricsFetcher struct {
	platform account.Platform
}

func NewFallbackMetricsFetcher(platform account.Platform) *FallbackMetricsFetcher {
	return &FallbackMetricsFetcher{platform: platform}
}

func (f *FallbackMetricsFetcher) FetchMetrics(_ context.Context, _ string, _ string) (*MetricsResult, error) {
	return &MetricsResult{
		SyncStatus: SyncStatusUnsupportedScope,
		SyncError:  fmt.Sprintf("Platform %s memerlukan izin/scope analytics resmi yang belum tersedia atau dapat diisi manual", f.platform),
		RawJSON: map[string]any{
			"platform": string(f.platform),
			"reason":   "unsupported_scope",
		},
	}, nil
}

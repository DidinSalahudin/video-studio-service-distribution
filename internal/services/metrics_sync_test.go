package services_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	adapteranalytics "github.com/DidinSalahudin/service-distribution/internal/adapters/analytics"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	domainanalytics "github.com/DidinSalahudin/service-distribution/internal/domain/analytics"
	domainpub "github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/services"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockMetricsRepo struct {
	targets   []domainanalytics.SyncTargetRecord
	metrics   map[uuid.UUID]*domainanalytics.PublicationMetric
	snapshots map[string]*domainanalytics.PublicationMetricsSnapshot
}

func newMockMetricsRepo() *mockMetricsRepo {
	return &mockMetricsRepo{
		metrics:   make(map[uuid.UUID]*domainanalytics.PublicationMetric),
		snapshots: make(map[string]*domainanalytics.PublicationMetricsSnapshot),
	}
}

func (m *mockMetricsRepo) UpsertMetric(_ context.Context, metric *domainanalytics.PublicationMetric) error {
	cp := *metric
	m.metrics[metric.PublicationTargetID] = &cp
	return nil
}

func (m *mockMetricsRepo) UpsertDailySnapshot(_ context.Context, snap *domainanalytics.PublicationMetricsSnapshot) error {
	dateKey := snap.SnapshotDate.UTC().Format("2006-01-02")
	key := snap.PublicationTargetID.String() + ":" + dateKey
	cp := *snap
	cp.SnapshotDate = snap.SnapshotDate.UTC().Truncate(24 * time.Hour)
	m.snapshots[key] = &cp
	return nil
}

func (m *mockMetricsRepo) ListSyncableTargets(_ context.Context, workspaceID uuid.UUID, pubID *uuid.UUID, _ *time.Time, _ int) ([]domainanalytics.SyncTargetRecord, error) {
	var out []domainanalytics.SyncTargetRecord
	for _, t := range m.targets {
		if workspaceID != uuid.Nil && t.WorkspaceID != workspaceID {
			continue
		}
		if pubID != nil && *pubID != uuid.Nil && t.PublicationID != *pubID {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

func (m *mockMetricsRepo) GetSummaryByWorkspace(_ context.Context, _ uuid.UUID, _, _ string) (*domainanalytics.WorkspaceAnalyticsSummary, error) {
	return &domainanalytics.WorkspaceAnalyticsSummary{}, nil
}

func (m *mockMetricsRepo) GetByPublicationID(_ context.Context, _, _ uuid.UUID) (*domainanalytics.PublicationAnalyticsDetail, error) {
	return &domainanalytics.PublicationAnalyticsDetail{}, nil
}

func (m *mockMetricsRepo) UpdateManualMetric(_ context.Context, _, _ uuid.UUID, _ domainanalytics.ManualMetricsUpdateInput) (*domainanalytics.PublicationMetric, error) {
	return nil, nil
}

type mockAccountTokenStore struct {
	accounts       map[uuid.UUID]*account.SocialAccount
	updatedTokCall int
}

func (m *mockAccountTokenStore) GetAccountByID(_ context.Context, workspaceID, id uuid.UUID) (*account.SocialAccount, error) {
	a, ok := m.accounts[id]
	if !ok || (workspaceID != uuid.Nil && a.WorkspaceID != workspaceID) {
		return nil, account.ErrAccountNotFound
	}
	return a, nil
}

func (m *mockAccountTokenStore) UpdateTokens(_ context.Context, id uuid.UUID, accessTokenEnc, refreshTokenEnc []byte, expiresAt *time.Time) error {
	a, ok := m.accounts[id]
	if !ok {
		return account.ErrAccountNotFound
	}
	a.AccessTokenEnc = accessTokenEnc
	if refreshTokenEnc != nil {
		a.RefreshTokenEnc = refreshTokenEnc
	}
	a.TokenExpiresAt = expiresAt
	m.updatedTokCall++
	return nil
}

type mockRefresher struct {
	platform account.Platform
	called   int
}

func (m *mockRefresher) Platform() account.Platform { return m.platform }
func (m *mockRefresher) GetAuthURL(_, _ string) (string, error) { return "", nil }
func (m *mockRefresher) ExchangeCode(_ context.Context, _, _ string) (*domainpub.TokenResult, error) {
	return nil, nil
}
func (m *mockRefresher) RefreshToken(_ context.Context, refreshToken string) (*domainpub.TokenResult, error) {
	m.called++
	return &domainpub.TokenResult{
		AccessToken:  "fresh-yt-access-token",
		RefreshToken: refreshToken,
		ExpiresIn:    1 * time.Hour,
	}, nil
}
func (m *mockRefresher) PublishVideo(_ context.Context, _ domainpub.PublishVideoRequest) (*domainpub.PublishVideoResult, error) {
	return nil, nil
}

func TestMetricsSyncService_AutoRefreshesExpiredTokenAndIdempotentDailySnapshots(t *testing.T) {
	vault, err := crypto.NewVault("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	require.NoError(t, err)

	oldEnc, err := vault.Encrypt("stale-yt-token")
	require.NoError(t, err)
	refreshEnc, err := vault.Encrypt("yt-refresh-token")
	require.NoError(t, err)

	var seenAuthHeaders []string
	viewCount := "2500"
	ytMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuthHeaders = append(seenAuthHeaders, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{
					"id": "yt-vid-001",
					"statistics": map[string]string{
						"viewCount":    viewCount,
						"likeCount":    "125",
						"commentCount": "25",
					},
				},
			},
		})
	}))
	defer ytMock.Close()

	wsID := uuid.New()
	pubID := uuid.New()
	ytTargetID := uuid.New()
	ttTargetID := uuid.New()
	accYTID := uuid.New()
	accTTID := uuid.New()
	fixedNow := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	expiredAt := fixedNow.Add(-5 * time.Minute)

	metricsRepo := newMockMetricsRepo()
	metricsRepo.targets = []domainanalytics.SyncTargetRecord{
		{
			TargetID:        ytTargetID,
			PublicationID:   pubID,
			WorkspaceID:     wsID,
			ClipID:          uuid.New(),
			SocialAccountID: accYTID,
			Platform:        "YOUTUBE",
			PlatformPostID:  "yt-vid-001",
		},
		{
			TargetID:        ttTargetID,
			PublicationID:   pubID,
			WorkspaceID:     wsID,
			ClipID:          uuid.New(),
			SocialAccountID: accTTID,
			Platform:        "TIKTOK",
			PlatformPostID:  "tt-vid-999",
		},
	}

	ttEnc, _ := vault.Encrypt("tt-access")
	accStore := &mockAccountTokenStore{
		accounts: map[uuid.UUID]*account.SocialAccount{
			accYTID: {
				ID:              accYTID,
				WorkspaceID:     wsID,
				Platform:        account.PlatformYouTube,
				AccessTokenEnc:  oldEnc,
				RefreshTokenEnc: refreshEnc,
				TokenExpiresAt:  &expiredAt,
			},
			accTTID: {
				ID:             accTTID,
				WorkspaceID:    wsID,
				Platform:       account.PlatformTikTok,
				AccessTokenEnc: ttEnc,
			},
		},
	}

	refresher := &mockRefresher{platform: account.PlatformYouTube}
	pubFactory := publisher.NewFactory(refresher)
	reg := adapteranalytics.NewFetcherRegistry(ytMock.Client())
	reg.Register(account.PlatformYouTube, adapteranalytics.NewYouTubeMetricsFetcher(ytMock.URL, ytMock.Client()))

	svc := services.NewMetricsSyncService(metricsRepo, accStore, vault, pubFactory, reg, nil, nil).
		WithNowFunc(func() time.Time { return fixedNow })

	// 1st sync on 2026-12-05 -> auto refreshes token & creates 1 snapshot
	report1, err := svc.SyncWorkspace(context.Background(), wsID, "trace-1")
	require.NoError(t, err)
	assert.Equal(t, 2, report1.TotalTargets)
	assert.Equal(t, 1, report1.SyncedCount)
	assert.Equal(t, 1, report1.UnsupportedCount)
	assert.Equal(t, 0, report1.FailedCount)
	assert.Equal(t, 1, refresher.called)
	assert.Equal(t, 1, accStore.updatedTokCall)
	require.Equal(t, []string{"Bearer fresh-yt-access-token"}, seenAuthHeaders)
	assert.Equal(t, int64(2500), metricsRepo.metrics[ytTargetID].Views)
	assert.Len(t, metricsRepo.snapshots, 1)

	// 2nd sync same day with updated views -> still 1 daily snapshot (idempotent key)
	viewCount = "3100"
	report2, err := svc.SyncPublication(context.Background(), wsID, pubID, "trace-2")
	require.NoError(t, err)
	assert.Equal(t, 1, report2.SyncedCount)
	assert.Equal(t, int64(3100), metricsRepo.metrics[ytTargetID].Views)
	assert.Len(t, metricsRepo.snapshots, 1)
	snap := metricsRepo.snapshots[ytTargetID.String()+":2026-12-05"]
	require.NotNil(t, snap)
	assert.Equal(t, int64(3100), snap.Views)
}

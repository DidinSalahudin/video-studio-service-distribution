package analytics_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/analytics"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestYouTubeMetricsFetcher(t *testing.T) {
	t.Run("200 OK parses statistics and calculates engagement_rate accurately", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Equal(t, "Bearer yt-token-123", r.Header.Get("Authorization"))
			assert.Equal(t, "statistics,contentDetails,status", r.URL.Query().Get("part"))
			assert.Equal(t, "abc123XYZ", r.URL.Query().Get("id"))

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id": "abc123XYZ",
						"statistics": map[string]string{
							"viewCount":    "10000",
							"likeCount":    "525",
							"commentCount": "75",
						},
						"contentDetails": map[string]string{
							"duration": "PT42S",
						},
						"status": map[string]string{
							"privacyStatus": "public",
							"uploadStatus":  "processed",
						},
					},
				},
			})
		}))
		defer srv.Close()

		fetcher := analytics.NewYouTubeMetricsFetcher(srv.URL, srv.Client())
		res, err := fetcher.FetchMetrics(context.Background(), "yt-token-123", "abc123XYZ")
		require.NoError(t, err)
		assert.Equal(t, int64(10000), res.Views)
		assert.Equal(t, int64(525), res.Likes)
		assert.Equal(t, int64(75), res.Comments)
		assert.Equal(t, float64(6.0), res.EngagementRate) // (525+75)/10000*100 = 6.00
		assert.Equal(t, analytics.SyncStatusSynced, res.SyncStatus)
		assert.NotEmpty(t, res.RawJSON)
	})

	t.Run("401 unauthorized returns ErrUnauthorized", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":401,"message":"Invalid Credentials"}}`))
		}))
		defer srv.Close()

		fetcher := analytics.NewYouTubeMetricsFetcher(srv.URL, srv.Client())
		_, err := fetcher.FetchMetrics(context.Background(), "expired-tok", "abc123XYZ")
		require.Error(t, err)
		assert.ErrorIs(t, err, analytics.ErrUnauthorized)
	})

	t.Run("403 quotaExceeded returns ErrQuotaExceeded", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":403,"message":"The request cannot be completed because you have exceeded your quota.","errors":[{"reason":"quotaExceeded","domain":"youtube.quota"}]}}`))
		}))
		defer srv.Close()

		fetcher := analytics.NewYouTubeMetricsFetcher(srv.URL, srv.Client())
		_, err := fetcher.FetchMetrics(context.Background(), "yt-token-123", "abc123XYZ")
		require.Error(t, err)
		assert.ErrorIs(t, err, analytics.ErrQuotaExceeded)
	})

	t.Run("404 or empty items returns ErrVideoNotFound", func(t *testing.T) {
		srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":404,"message":"Video not found"}}`))
		}))
		defer srv404.Close()

		fetcher := analytics.NewYouTubeMetricsFetcher(srv404.URL, srv404.Client())
		_, err := fetcher.FetchMetrics(context.Background(), "yt-token-123", "deleted-id")
		require.Error(t, err)
		assert.ErrorIs(t, err, analytics.ErrVideoNotFound)

		srvEmpty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[]}`))
		}))
		defer srvEmpty.Close()

		fetcherEmpty := analytics.NewYouTubeMetricsFetcher(srvEmpty.URL, srvEmpty.Client())
		_, err = fetcherEmpty.FetchMetrics(context.Background(), "yt-token-123", "deleted-id")
		require.Error(t, err)
		assert.ErrorIs(t, err, analytics.ErrVideoNotFound)
	})
}

func TestFallbackMetricsFetcher_UnsupportedScope(t *testing.T) {
	reg := analytics.NewFetcherRegistry(nil)
	for _, platform := range []account.Platform{account.PlatformTikTok, account.PlatformInstagram, account.PlatformFacebook} {
		fetcher, err := reg.Get(platform)
		require.NoError(t, err)
		res, err := fetcher.FetchMetrics(context.Background(), "tok", "post-1")
		require.NoError(t, err)
		assert.Equal(t, analytics.SyncStatusUnsupportedScope, res.SyncStatus)
	}
}

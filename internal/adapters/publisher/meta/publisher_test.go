package meta_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher/meta"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestMetaPublisher_GetAuthURL(t *testing.T) {
	pub := meta.NewMetaPublisher("meta-app-id", "meta-secret", "http://localhost:8000/callback", account.PlatformFacebook, nil)
	assert.Equal(t, account.PlatformFacebook, pub.Platform())

	url, err := pub.GetAuthURL("state-meta-123", "")
	require.NoError(t, err)
	assert.Contains(t, url, "client_id=meta-app-id")
	assert.Contains(t, url, "state=state-meta-123")
	assert.Contains(t, url, "redirect_uri=http%3A%2F%2Flocalhost%3A8000%2Fcallback")
	assert.Contains(t, url, "pages_manage_posts")

	// Instagram should also include instagram_content_publish scope
	igPub := meta.NewMetaPublisher("meta-app-id", "meta-secret", "http://localhost:8000/callback", account.PlatformInstagram, nil)
	igURL, err := igPub.GetAuthURL("state-ig", "")
	require.NoError(t, err)
	assert.Contains(t, igURL, "instagram_content_publish")
}

func TestMetaPublisher_ExchangeCode(t *testing.T) {
	ctx := context.Background()

	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "/oauth/access_token") {
				respJSON := `{
					"access_token": "EAAG_long_lived_token_123",
					"token_type": "bearer",
					"expires_in": 5184000
				}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(respJSON)),
					Header:     make(http.Header),
				}, nil
			}

			if strings.Contains(req.URL.Path, "/me") && !strings.Contains(req.URL.Path, "/me/accounts") {
				respJSON := `{
					"id": "fb_user_1001",
					"name": "Studio Production",
					"picture": {
						"data": { "url": "https://graph.facebook.com/avatar.jpg" }
					}
				}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(respJSON)),
					Header:     make(http.Header),
				}, nil
			}

			if strings.Contains(req.URL.Path, "/me/accounts") {
				respJSON := `{
					"data": [
						{
							"id": "fb_page_555",
							"name": "Official Fanpage",
							"access_token": "page_token_xyz",
							"instagram_business_account": {
								"id": "ig_biz_888",
								"username": "official_ig"
							}
						}
					]
				}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(respJSON)),
					Header:     make(http.Header),
				}, nil
			}

			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       io.NopCloser(strings.NewReader("not found")),
			}, nil
		}),
	}

	t.Run("facebook exchange code", func(t *testing.T) {
		pub := meta.NewMetaPublisher("app-id", "secret", "http://callback", account.PlatformFacebook, httpClient)
		res, err := pub.ExchangeCode(ctx, "auth-code", "")
		require.NoError(t, err)
		assert.Equal(t, "fb_page_555", res.PlatformAccountID)
		assert.Equal(t, "Official Fanpage", res.AccountName)
		assert.Equal(t, "page_token_xyz", res.AccessToken)
		assert.True(t, res.ExpiresIn > 24*time.Hour)
	})

	t.Run("instagram exchange code resolves ig business account", func(t *testing.T) {
		pub := meta.NewMetaPublisher("app-id", "secret", "http://callback", account.PlatformInstagram, httpClient)
		res, err := pub.ExchangeCode(ctx, "auth-code", "")
		require.NoError(t, err)
		assert.Equal(t, "ig_biz_888", res.PlatformAccountID)
		assert.Equal(t, "official_ig", res.AccountName)
	})
}

func TestMetaPublisher_RefreshToken(t *testing.T) {
	ctx := context.Background()

	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "/oauth/access_token") {
				assert.Equal(t, "fb_exchange_token", req.URL.Query().Get("grant_type"))
				assert.Equal(t, "old_token", req.URL.Query().Get("fb_exchange_token"))

				respJSON := `{
					"access_token": "new_long_lived_token",
					"token_type": "bearer",
					"expires_in": 5184000
				}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(respJSON)),
					Header:     make(http.Header),
				}, nil
			}
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
		}),
	}

	pub := meta.NewMetaPublisher("app-id", "secret", "http://callback", account.PlatformFacebook, httpClient)
	res, err := pub.RefreshToken(ctx, "old_token")
	require.NoError(t, err)
	assert.Equal(t, "new_long_lived_token", res.AccessToken)
}

func TestMetaPublisher_PublishVideo(t *testing.T) {
	ctx := context.Background()

	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodPost && strings.Contains(req.URL.Path, "/me/videos") {
				assert.Equal(t, "Bearer valid_token", req.Header.Get("Authorization"))

				respJSON := `{"id": "fb_video_98765"}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(respJSON)),
					Header:     make(http.Header),
				}, nil
			}
			return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader("bad request"))}, nil
		}),
	}

	pub := meta.NewMetaPublisher("app-id", "secret", "http://callback", account.PlatformFacebook, httpClient)
	res, err := pub.PublishVideo(ctx, publisher.PublishVideoRequest{
		AccessToken: "valid_token",
		Title:       "Sample Reels",
		Description: "Caption here",
		VideoReader: strings.NewReader("fake video binary stream"),
	})

	require.NoError(t, err)
	assert.Equal(t, "fb_video_98765", res.PlatformPostID)
	assert.Equal(t, "https://facebook.com/fb_video_98765", res.PlatformPostURL)
}

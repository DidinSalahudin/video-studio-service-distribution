package tiktok_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher/tiktok"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestTikTokPublisher_GetAuthURL(t *testing.T) {
	pub := tiktok.NewTikTokPublisher("client-key-123", "secret", "http://localhost:8000/callback", nil)
	assert.Equal(t, account.PlatformTikTok, pub.Platform())

	url, err := pub.GetAuthURL("state-tiktok-999", "")
	require.NoError(t, err)
	assert.Contains(t, url, "client_key=client-key-123")
	assert.Contains(t, url, "state=state-tiktok-999")
	assert.Contains(t, url, "redirect_uri=http%3A%2F%2Flocalhost%3A8000%2Fcallback")
	assert.Contains(t, url, "video.publish")
}

func TestTikTokPublisher_ExchangeCode(t *testing.T) {
	ctx := context.Background()

	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "/v2/oauth/token/") {
				respJSON := `{
					"data": {
						"open_id": "tt_open_id_12345",
						"scope": "user.info.basic,video.publish",
						"access_token": "act.tiktok_access_token",
						"expires_in": 86400,
						"refresh_token": "rft.tiktok_refresh_token",
						"refresh_expires_in": 31536000,
						"token_type": "Bearer"
					},
					"error": { "code": "ok", "message": "" }
				}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(respJSON)),
					Header:     make(http.Header),
				}, nil
			}

			if strings.Contains(req.URL.Path, "/v2/user/info/") {
				respJSON := `{
					"data": {
						"user": {
							"open_id": "tt_open_id_12345",
							"display_name": "Antigravity Creator",
							"avatar_url": "https://p16-va.tiktokcdn.com/avatar.jpg"
						}
					},
					"error": { "code": "ok", "message": "" }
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

	pub := tiktok.NewTikTokPublisher("client-key", "secret", "http://callback", httpClient)
	res, err := pub.ExchangeCode(ctx, "code-123", "")
	require.NoError(t, err)
	assert.Equal(t, "tt_open_id_12345", res.PlatformAccountID)
	assert.Equal(t, "Antigravity Creator", res.AccountName)
	assert.Equal(t, "act.tiktok_access_token", res.AccessToken)
	assert.Equal(t, "rft.tiktok_refresh_token", res.RefreshToken)
	assert.Equal(t, 24*time.Hour, res.ExpiresIn)
}

func TestTikTokPublisher_RefreshToken(t *testing.T) {
	ctx := context.Background()

	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "/v2/oauth/token/") {
				respJSON := `{
					"data": {
						"open_id": "tt_open_id_12345",
						"access_token": "act.new_tiktok_token",
						"expires_in": 86400,
						"refresh_token": "rft.new_refresh_token"
					},
					"error": { "code": "ok", "message": "" }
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

	pub := tiktok.NewTikTokPublisher("client-key", "secret", "http://callback", httpClient)
	res, err := pub.RefreshToken(ctx, "rft.old_token")
	require.NoError(t, err)
	assert.Equal(t, "act.new_tiktok_token", res.AccessToken)
	assert.Equal(t, "rft.new_refresh_token", res.RefreshToken)
}

func TestTikTokPublisher_PublishVideo(t *testing.T) {
	ctx := context.Background()

	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodPost && strings.Contains(req.URL.Path, "/v2/post/publish/video/init/") {
				respJSON := `{
					"data": {
						"publish_id": "v_pub_78901",
						"upload_url": "https://open-upload.tiktokapis.com/video/upload/chunk123"
					},
					"error": { "code": "ok", "message": "" }
				}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(respJSON)),
					Header:     make(http.Header),
				}, nil
			}

			if req.Method == http.MethodPut && strings.Contains(req.URL.Host, "open-upload.tiktokapis.com") {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader("")),
					Header:     make(http.Header),
				}, nil
			}

			return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(""))}, nil
		}),
	}

	pub := tiktok.NewTikTokPublisher("client-key", "secret", "http://callback", httpClient)
	res, err := pub.PublishVideo(ctx, publisher.PublishVideoRequest{
		AccessToken:    "act.valid_token",
		Title:          "Trending Dance Clip",
		Hashtags:       []string{"fyp", "viral"},
		VideoSizeBytes: 100,
		VideoReader:    strings.NewReader("fake binary data of length 100 bytes here"),
	})

	require.NoError(t, err)
	assert.Equal(t, "v_pub_78901", res.PlatformPostID)
	assert.Contains(t, res.PlatformPostURL, "v_pub_78901")
}

package youtube_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher/youtube"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestOAuthClient_GetAuthURL(t *testing.T) {
	client := youtube.NewOAuthClient(
		"test-client-id.apps.googleusercontent.com",
		"test-client-secret",
		"http://localhost:8000/api/distribution/v1/oauth/youtube/callback",
		nil,
	)

	t.Run("success with default redirect", func(t *testing.T) {
		authURL, err := client.GetAuthURL("csrf-state-123", "")
		require.NoError(t, err)

		parsed, err := url.Parse(authURL)
		require.NoError(t, err)
		assert.Equal(t, "accounts.google.com", parsed.Host)
		assert.Equal(t, "/o/oauth2/v2/auth", parsed.Path)

		q := parsed.Query()
		assert.Equal(t, "test-client-id.apps.googleusercontent.com", q.Get("client_id"))
		assert.Equal(t, "http://localhost:8000/api/distribution/v1/oauth/youtube/callback", q.Get("redirect_uri"))
		assert.Equal(t, "code", q.Get("response_type"))
		assert.Equal(t, "offline", q.Get("access_type"))
		assert.Equal(t, "consent", q.Get("prompt"))
		assert.Equal(t, "csrf-state-123", q.Get("state"))
		assert.Contains(t, q.Get("scope"), "youtube.upload")
	})

	t.Run("success with custom redirect", func(t *testing.T) {
		authURL, err := client.GetAuthURL("csrf-456", "http://localhost:3000/callback")
		require.NoError(t, err)
		assert.Contains(t, authURL, "redirect_uri=http%3A%2F%2Flocalhost%3A3000%2Fcallback")
	})

	t.Run("missing client_id returns error", func(t *testing.T) {
		badClient := youtube.NewOAuthClient("", "secret", "http://callback", nil)
		_, err := badClient.GetAuthURL("state", "")
		assert.Error(t, err)
	})
}

func TestOAuthClient_ExchangeCode(t *testing.T) {
	ctx := context.Background()

	t.Run("success exchange and channel lookup", func(t *testing.T) {
		httpClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				// Handle Token Exchange Request
				if req.Method == http.MethodPost && req.URL.Host == "oauth2.googleapis.com" {
					body, _ := io.ReadAll(req.Body)
					assert.Contains(t, string(body), "grant_type=authorization_code")
					assert.Contains(t, string(body), "code=auth-code-valid")

					respJSON := `{
						"access_token": "ya29.valid-access-token",
						"expires_in": 3600,
						"refresh_token": "1//valid-refresh-token",
						"scope": "https://www.googleapis.com/auth/youtube.upload https://www.googleapis.com/auth/youtube.readonly",
						"token_type": "Bearer"
					}`
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(respJSON)),
						Header:     make(http.Header),
					}, nil
				}

				// Handle Channel Lookup Request
				if req.Method == http.MethodGet && strings.Contains(req.URL.Path, "/youtube/v3/channels") {
					assert.Equal(t, "Bearer ya29.valid-access-token", req.Header.Get("Authorization"))

					respJSON := `{
						"items": [
							{
								"id": "UC1234567890ABCDEF",
								"snippet": {
									"title": "Deddy Corbuzier Shorts",
									"thumbnails": {
										"default": { "url": "https://yt3.ggpht.com/avatar.jpg" }
									}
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
					Body:       io.NopCloser(strings.NewReader(`{}`)),
				}, nil
			}),
		}

		client := youtube.NewOAuthClient("cid", "sec", "http://callback", httpClient)
		res, err := client.ExchangeCode(ctx, "auth-code-valid", "")
		require.NoError(t, err)

		assert.Equal(t, "ya29.valid-access-token", res.AccessToken)
		assert.Equal(t, "1//valid-refresh-token", res.RefreshToken)
		assert.Equal(t, 3600*time.Second, res.ExpiresIn)
		assert.Equal(t, "UC1234567890ABCDEF", res.PlatformAccountID)
		assert.Equal(t, "Deddy Corbuzier Shorts", res.AccountName)
		require.NotNil(t, res.AvatarURL)
		assert.Equal(t, "https://yt3.ggpht.com/avatar.jpg", *res.AvatarURL)
		assert.Len(t, res.Scopes, 2)
	})

	t.Run("token exchange error (invalid code)", func(t *testing.T) {
		httpClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Body:       io.NopCloser(strings.NewReader(`{"error":"invalid_grant","error_description":"Malformed auth code."}`)),
					Header:     make(http.Header),
				}, nil
			}),
		}

		client := youtube.NewOAuthClient("cid", "sec", "http://callback", httpClient)
		_, err := client.ExchangeCode(ctx, "bad-code", "")
		assert.ErrorIs(t, err, youtube.ErrExchangeCodeFailed)
	})
}

func TestOAuthClient_RefreshToken(t *testing.T) {
	ctx := context.Background()

	t.Run("success refresh", func(t *testing.T) {
		httpClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				body, _ := io.ReadAll(req.Body)
				assert.Contains(t, string(body), "grant_type=refresh_token")
				assert.Contains(t, string(body), "refresh_token=1%2F%2Fexisting-refresh-token")

				respJSON := `{
					"access_token": "ya29.new-refreshed-token",
					"expires_in": 3600,
					"scope": "https://www.googleapis.com/auth/youtube.upload",
					"token_type": "Bearer"
				}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(respJSON)),
					Header:     make(http.Header),
				}, nil
			}),
		}

		client := youtube.NewOAuthClient("cid", "sec", "http://callback", httpClient)
		res, err := client.RefreshToken(ctx, "1//existing-refresh-token")
		require.NoError(t, err)

		assert.Equal(t, "ya29.new-refreshed-token", res.AccessToken)
		assert.Equal(t, "1//existing-refresh-token", res.RefreshToken) // Retained
		assert.Equal(t, 3600*time.Second, res.ExpiresIn)
	})

	t.Run("refresh error (revoked token)", func(t *testing.T) {
		httpClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Body:       io.NopCloser(strings.NewReader(`{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)),
					Header:     make(http.Header),
				}, nil
			}),
		}

		client := youtube.NewOAuthClient("cid", "sec", "http://callback", httpClient)
		_, err := client.RefreshToken(ctx, "revoked-token")
		assert.ErrorIs(t, err, youtube.ErrRefreshTokenFailed)
	})
}

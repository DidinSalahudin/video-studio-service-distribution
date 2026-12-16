package youtube_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher/youtube"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVideoUploader_UploadVideo(t *testing.T) {
	ctx := context.Background()
	mockVideoContent := []byte("fake-mp4-video-stream-binary-bytes")

	t.Run("success upload shorts with resumable flow", func(t *testing.T) {
		initiateCalled := false
		streamCalled := false

		httpClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				// 1. Check Initiate Request
				if req.Method == http.MethodPost && strings.Contains(req.URL.Path, "/upload/youtube/v3/videos") {
					initiateCalled = true
					assert.Equal(t, "Bearer ya29.test-access-token", req.Header.Get("Authorization"))
					assert.Equal(t, "application/json; charset=UTF-8", req.Header.Get("Content-Type"))
					assert.Equal(t, "34", req.Header.Get("X-Upload-Content-Length")) // len of mockVideoContent
					assert.Equal(t, "video/mp4", req.Header.Get("X-Upload-Content-Type"))

					body, _ := io.ReadAll(req.Body)
					assert.Contains(t, string(body), "Momen Lucu Podcast #shorts")
					assert.Contains(t, string(body), "podcast")

					headers := make(http.Header)
					headers.Set("Location", "https://www.googleapis.com/upload/youtube/v3/videos?upload_id=session_xyz987")
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     headers,
						Body:       io.NopCloser(strings.NewReader("")),
					}, nil
				}

				// 2. Check Stream Binary PUT Request
				if req.Method == http.MethodPut && strings.Contains(req.URL.RawQuery, "upload_id=session_xyz987") {
					streamCalled = true
					assert.Equal(t, "Bearer ya29.test-access-token", req.Header.Get("Authorization"))
					assert.Equal(t, "video/mp4", req.Header.Get("Content-Type"))
					assert.Equal(t, int64(34), req.ContentLength)

					body, _ := io.ReadAll(req.Body)
					assert.Equal(t, mockVideoContent, body)

					respJSON := `{"id": "yt_video_12345"}`
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(respJSON)),
					}, nil
				}

				return &http.Response{
					StatusCode: http.StatusNotFound,
					Body:       io.NopCloser(strings.NewReader("not found")),
				}, nil
			}),
		}

		uploader := youtube.NewVideoUploader(httpClient)
		res, err := uploader.UploadVideo(ctx, publisher.PublishVideoRequest{
			AccessToken:    "ya29.test-access-token",
			Title:          "Momen Lucu Podcast",
			Description:    "Klip seru podcast hari ini",
			Hashtags:       []string{"podcast", "viral"},
			IsShorts:       true,
			VideoSizeBytes: int64(len(mockVideoContent)),
			ContentType:    "video/mp4",
			VideoReader:    bytes.NewReader(mockVideoContent),
			Config: map[string]interface{}{
				"privacy":     "public",
				"category_id": "22",
			},
		})

		require.NoError(t, err)
		assert.True(t, initiateCalled)
		assert.True(t, streamCalled)
		assert.NotNil(t, res)
		assert.Equal(t, "yt_video_12345", res.PlatformPostID)
		assert.Equal(t, "https://youtube.com/shorts/yt_video_12345", res.PlatformPostURL)
		assert.False(t, res.PublishedAt.IsZero())
	})

	t.Run("shorts title already containing hashtag does not duplicate", func(t *testing.T) {
		httpClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodPost {
					body, _ := io.ReadAll(req.Body)
					assert.NotContains(t, string(body), "#shorts #shorts")
					assert.Contains(t, string(body), "Momen #shorts")

					headers := make(http.Header)
					headers.Set("Location", "https://upload.url/stream")
					return &http.Response{StatusCode: http.StatusOK, Header: headers, Body: io.NopCloser(strings.NewReader(""))}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"id": "vid999"}`)),
				}, nil
			}),
		}

		uploader := youtube.NewVideoUploader(httpClient)
		res, err := uploader.UploadVideo(ctx, publisher.PublishVideoRequest{
			AccessToken:    "ya29.token",
			Title:          "Momen #shorts",
			IsShorts:       true,
			VideoSizeBytes: 10,
			VideoReader:    strings.NewReader("0123456789"),
		})
		require.NoError(t, err)
		assert.Equal(t, "vid999", res.PlatformPostID)
	})

	t.Run("validation error on missing access token", func(t *testing.T) {
		uploader := youtube.NewVideoUploader(nil)
		_, err := uploader.UploadVideo(ctx, publisher.PublishVideoRequest{
			VideoReader: strings.NewReader("content"),
		})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "access_token is required")
	})

	t.Run("validation error on nil video reader", func(t *testing.T) {
		uploader := youtube.NewVideoUploader(nil)
		_, err := uploader.UploadVideo(ctx, publisher.PublishVideoRequest{
			AccessToken: "valid-token",
			VideoReader: nil,
		})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "video reader cannot be nil")
	})

	t.Run("initiate session error handling", func(t *testing.T) {
		httpClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusForbidden,
					Body:       io.NopCloser(strings.NewReader(`{"error": {"message": "quotaExceeded"}}`)),
				}, nil
			}),
		}

		uploader := youtube.NewVideoUploader(httpClient)
		_, err := uploader.UploadVideo(ctx, publisher.PublishVideoRequest{
			AccessToken: "ya29.token",
			VideoReader: strings.NewReader("content"),
		})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "quotaExceeded")
	})

	t.Run("streaming error handling", func(t *testing.T) {
		httpClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodPost {
					headers := make(http.Header)
					headers.Set("Location", "https://upload.url/stream")
					return &http.Response{StatusCode: http.StatusOK, Header: headers, Body: io.NopCloser(strings.NewReader(""))}, nil
				}
				return &http.Response{
					StatusCode: http.StatusInternalServerError,
					Body:       io.NopCloser(strings.NewReader(`internal upload server error`)),
				}, nil
			}),
		}

		uploader := youtube.NewVideoUploader(httpClient)
		_, err := uploader.UploadVideo(ctx, publisher.PublishVideoRequest{
			AccessToken: "ya29.token",
			VideoReader: strings.NewReader("content"),
		})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "HTTP 500")
	})
}

func TestYouTubePublisher(t *testing.T) {
	pub := youtube.NewYouTubePublisher("client-id", "client-secret", "http://callback", nil)
	assert.Equal(t, account.PlatformYouTube, pub.Platform())

	authURL, err := pub.GetAuthURL("state123", "")
	require.NoError(t, err)
	assert.Contains(t, authURL, "state=state123")
}

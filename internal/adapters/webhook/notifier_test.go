package webhook_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/webhook"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestNotifier_Notify(t *testing.T) {
	ctx := context.Background()
	pubID := uuid.New()
	clipID := uuid.New()
	wsID := uuid.New()
	targetID := uuid.New()
	secret := "test-webhook-secret-key"

	t.Run("success dispatch with hmac signature", func(t *testing.T) {
		called := false
		httpClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				called = true
				assert.Equal(t, "POST", req.Method)
				assert.Equal(t, "application/json", req.Header.Get("Content-Type"))

				sigHeader := req.Header.Get("X-Distribution-Signature")
				assert.True(t, strings.HasPrefix(sigHeader, "sha256="))
				hexSig := strings.TrimPrefix(sigHeader, "sha256=")

				body, _ := io.ReadAll(req.Body)
				assert.True(t, crypto.VerifyHMACSHA256(body, secret, hexSig))
				assert.Contains(t, string(body), pubID.String())
				assert.Contains(t, string(body), "COMPLETED")

				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"status":"ok"}`)),
				}, nil
			}),
		}

		notifier := webhook.NewNotifier("http://localhost:8081/api/v1/webhooks/distribution", secret, httpClient)
		err := notifier.Notify(ctx, webhook.WebhookPayload{
			PublicationID: pubID,
			ClipID:        clipID,
			WorkspaceID:   wsID,
			Status:        publication.StatusCompleted,
			Targets: []webhook.TargetWebhookSummary{
				{
					TargetID:        targetID,
					Platform:        account.PlatformYouTube,
					Status:          publication.TargetPublished,
					PlatformPostID:  "yt123",
					PlatformPostURL: "https://youtube.com/shorts/yt123",
				},
			},
			CompletedAt: time.Now(),
		})

		require.NoError(t, err)
		assert.True(t, called)
	})

	t.Run("empty url skips silently", func(t *testing.T) {
		notifier := webhook.NewNotifier("", "", nil)
		err := notifier.Notify(ctx, webhook.WebhookPayload{
			PublicationID: pubID,
		})
		require.NoError(t, err)
	})

	t.Run("upstream error returns error", func(t *testing.T) {
		httpClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusInternalServerError,
					Body:       io.NopCloser(strings.NewReader("server crash")),
				}, nil
			}),
		}

		notifier := webhook.NewNotifier("http://upstream/webhook", secret, httpClient)
		err := notifier.Notify(ctx, webhook.WebhookPayload{PublicationID: pubID})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "HTTP 500")
	})
}

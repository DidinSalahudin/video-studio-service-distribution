package activitylog_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/pkg/activitylog"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShipper_BatchesScrubsAndFlushesOnShutdown(t *testing.T) {
	var mu sync.Mutex
	var received []activitylog.ActivityEvent
	var internalKey string
	var traceHeader string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/internal/logs", r.URL.Path)
		internalKey = r.Header.Get("X-Internal-Key")
		traceHeader = r.Header.Get("X-Trace-ID")

		var body struct {
			Events []activitylog.ActivityEvent `json:"events"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))

		mu.Lock()
		received = append(received, body.Events...)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	shipper := activitylog.NewShipper(activitylog.Options{
		CMSCoreURL:     srv.URL,
		InternalAPIKey: "internal-secret-123",
		ServiceName:    "service-distribution",
		BatchSize:      10,
		FlushInterval:  2 * time.Second,
	})

	wsID := uuid.New()
	shipper.Emit(activitylog.ActivityEvent{
		TraceID:     "trace-dist-1",
		WorkspaceID: &wsID,
		Feature:     "distribution",
		Action:      "publication.upload",
		Stage:       "youtube_resumable_upload",
		Level:       "ERROR",
		Status:      "FAILED",
		ErrorCode:   "OAUTH_TOKEN_EXPIRED",
		Message:     "Authorization: Bearer ya29.supersecretaccesstoken failed",
		ErrorDetail: "refresh failed with refresh_token=1//0eSecretValue",
		Metadata: map[string]any{
			"access_token":  "secret-abc",
			"refresh_token": "secret-def",
			"platform":      "YOUTUBE",
		},
	})

	require.NoError(t, shipper.Shutdown(context.Background()))

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, received, 1)
	ev := received[0]
	assert.Equal(t, "internal-secret-123", internalKey)
	assert.Equal(t, "trace-dist-1", traceHeader)
	assert.Equal(t, "service-distribution", ev.ServiceName)
	assert.Equal(t, "OAUTH_TOKEN_EXPIRED", ev.ErrorCode)
	assert.NotContains(t, ev.Message, "ya29.supersecretaccesstoken")
	assert.NotContains(t, ev.ErrorDetail, "1//0eSecretValue")
	assert.Equal(t, activitylog.RedactedPlaceholder, ev.Metadata["access_token"])
	assert.Equal(t, activitylog.RedactedPlaceholder, ev.Metadata["refresh_token"])
	assert.Equal(t, "YOUTUBE", ev.Metadata["platform"])
}

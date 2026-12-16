package queue_test

import (
	"encoding/json"
	"testing"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/queue"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPayloadSerialization(t *testing.T) {
	pubID := uuid.New()
	targetID := uuid.New()
	accountID := uuid.New()

	t.Run("publish execute payload", func(t *testing.T) {
		p := queue.PublishExecutePayload{
			PublicationID: pubID,
			TargetID:      targetID,
		}
		data, err := json.Marshal(p)
		require.NoError(t, err)

		var decoded queue.PublishExecutePayload
		require.NoError(t, json.Unmarshal(data, &decoded))
		assert.Equal(t, pubID, decoded.PublicationID)
		assert.Equal(t, targetID, decoded.TargetID)
	})

	t.Run("publish schedule payload", func(t *testing.T) {
		p := queue.PublishSchedulePayload{
			PublicationID: pubID,
		}
		data, err := json.Marshal(p)
		require.NoError(t, err)

		var decoded queue.PublishSchedulePayload
		require.NoError(t, json.Unmarshal(data, &decoded))
		assert.Equal(t, pubID, decoded.PublicationID)
	})

	t.Run("token refresh payload", func(t *testing.T) {
		p := queue.TokenRefreshPayload{
			AccountID: accountID,
		}
		data, err := json.Marshal(p)
		require.NoError(t, err)

		var decoded queue.TokenRefreshPayload
		require.NoError(t, json.Unmarshal(data, &decoded))
		assert.Equal(t, accountID, decoded.AccountID)
	})
}

func TestServerConfigDefaults(t *testing.T) {
	srv := queue.NewServer(queue.ServerConfig{
		RedisAddr:   "localhost:16379",
		RedisDB:     2,
		Concurrency: 0, // Should default to 5
	})
	assert.NotNil(t, srv)
}

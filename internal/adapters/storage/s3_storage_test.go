package storage_test

import (
	"testing"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/storage"
	"github.com/DidinSalahudin/service-distribution/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewS3Storage(t *testing.T) {
	var cfg config.Config
	cfg.Storage.Endpoint = "localhost:19000"
	cfg.Storage.AccessKey = "minioadmin"
	cfg.Storage.SecretKey = "minioadmin"
	cfg.Storage.BucketClips = "clips"

	s, err := storage.NewS3Storage(cfg)
	require.NoError(t, err)
	assert.NotNil(t, s)
}

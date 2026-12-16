package config_test

import (
	"os"
	"testing"

	"github.com/DidinSalahudin/service-distribution/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfig_Load(t *testing.T) {
	_ = os.Setenv("DATABASE_URL", "postgres://clipuser:clippass@localhost:15432/distribution_db?sslmode=disable")
	_ = os.Setenv("ENCRYPTION_MASTER_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	_ = os.Setenv("JWT_SECRET", "super-secret-jwt-key-min-16-chars")

	cfg, err := config.Load()
	require.NoError(t, err)
	assert.Equal(t, 8082, cfg.API.Port)
	assert.Equal(t, 2, cfg.Redis.DB)
	assert.Equal(t, "clips", cfg.Storage.BucketClips)

	key, err := cfg.GetEncryptionKey()
	require.NoError(t, err)
	assert.Len(t, key, 32)
}

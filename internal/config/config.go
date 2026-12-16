package config

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/kelseyhightower/envconfig"
)

type Config struct {
	API struct {
		Port          int    `envconfig:"API_PORT" default:"8082"`
		Env           string `envconfig:"API_ENV" default:"development"`
		PublicBaseURL string `envconfig:"API_PUBLIC_BASE_URL" default:"http://localhost:8000/api/distribution"`
	}

	Database struct {
		URL string `envconfig:"DATABASE_URL" default:"postgres://clipuser:clippass@localhost:15432/distribution_db?sslmode=disable"`
	}

	Redis struct {
		Addr        string `envconfig:"REDIS_ADDR" default:"localhost:16379"`
		DB          int    `envconfig:"REDIS_DB" default:"2"`
		Concurrency int    `envconfig:"WORKER_CONCURRENCY" default:"5"`
	}

	Security struct {
		JWTSecret           string `envconfig:"JWT_SECRET" default:"dev-jwt-secret-change-me-32bytes-min"`
		EncryptionMasterKey string `envconfig:"ENCRYPTION_MASTER_KEY" default:"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
		WebhookSecret       string `envconfig:"DISTRIBUTION_WEBHOOK_SECRET" default:"dev-webhook-secret-change-me"`
		CMSWebhookURL       string `envconfig:"CMS_WEBHOOK_URL" default:"http://localhost:8081/api/v1/webhooks/distribution"`
		CMSBaseURL          string `envconfig:"CMS_BASE_URL" default:""`
	}

	Observability struct {
		CMSCoreURL                 string `envconfig:"CMS_CORE_URL" default:""`
		InternalAPIKey             string `envconfig:"INTERNAL_API_KEY" default:"dev-internal-key"`
		MetricsSyncIntervalMinutes int    `envconfig:"METRICS_SYNC_INTERVAL_MINUTES" default:"30"`
		MetricsSyncStaleHours      int    `envconfig:"METRICS_SYNC_STALE_HOURS" default:"6"`
	}

	Storage struct {
		Endpoint    string `envconfig:"STORAGE_ENDPOINT" default:"localhost:19000"`
		AccessKey   string `envconfig:"STORAGE_ACCESS_KEY" default:"minioadmin"`
		SecretKey   string `envconfig:"STORAGE_SECRET_KEY" default:"minioadmin"`
		BucketClips string `envconfig:"STORAGE_BUCKET_CLIPS" default:"clips"`
		UseSSL      bool   `envconfig:"STORAGE_USE_SSL" default:"false"`
	}

	OAuth struct {
		GoogleClientID     string `envconfig:"GOOGLE_CLIENT_ID" default:""`
		GoogleClientSecret string `envconfig:"GOOGLE_CLIENT_SECRET" default:""`
		GoogleRedirectURI  string `envconfig:"GOOGLE_REDIRECT_URI" default:"http://localhost:8000/api/distribution/v1/oauth/youtube/callback"`

		MetaAppID       string `envconfig:"META_APP_ID" default:""`
		MetaAppSecret   string `envconfig:"META_APP_SECRET" default:""`
		MetaRedirectURI string `envconfig:"META_REDIRECT_URI" default:"http://localhost:8000/api/distribution/v1/oauth/meta/callback"`

		TikTokClientKey    string `envconfig:"TIKTOK_CLIENT_KEY" default:""`
		TikTokClientSecret string `envconfig:"TIKTOK_CLIENT_SECRET" default:""`
		TikTokRedirectURI  string `envconfig:"TIKTOK_REDIRECT_URI" default:"http://localhost:8000/api/distribution/v1/oauth/tiktok/callback"`
	}

	Docs struct {
		SpecPath string `envconfig:"DOCS_SPEC_PATH" default:"docs/api-spec.yaml"`
		Username string `envconfig:"DOCS_USERNAME" default:"admin"`
		Password string `envconfig:"DOCS_PASSWORD" default:"docs-change-me"`
	}
}

func (c *Config) GetCMSBaseURL() string {
	if base := strings.TrimRight(strings.TrimSpace(c.Security.CMSBaseURL), "/"); base != "" {
		return base
	}
	if raw := strings.TrimSpace(c.Security.CMSWebhookURL); raw != "" {
		if u, err := url.Parse(raw); err == nil && u.Scheme != "" && u.Host != "" {
			return fmt.Sprintf("%s://%s", u.Scheme, u.Host)
		}
	}
	return "http://localhost:8081"
}

func (c *Config) GetCMSCoreLogURL() string {
	if base := strings.TrimRight(strings.TrimSpace(c.Observability.CMSCoreURL), "/"); base != "" {
		return base
	}
	return c.GetCMSBaseURL()
}

func loadDotEnv() {
	file, err := os.Open(".env")
	if err != nil {
		return
	}
	defer func() {
		_ = file.Close()
	}()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])
		val = strings.Trim(val, `"'`)
		if os.Getenv(key) == "" {
			_ = os.Setenv(key, val)
		}
	}
}

func Load() (*Config, error) {
	loadDotEnv()

	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		return nil, fmt.Errorf("process env config: %w", err)
	}

	if cfg.Database.URL == "" {
		return nil, errors.New("DATABASE_URL is required")
	}

	if len(cfg.Security.JWTSecret) < 16 {
		return nil, errors.New("JWT_SECRET must be at least 16 characters")
	}

	// Validate encryption key (32 bytes or 64 hex characters)
	keyBytes, err := cfg.GetEncryptionKey()
	if err != nil {
		return nil, fmt.Errorf("invalid ENCRYPTION_MASTER_KEY: %w", err)
	}
	if len(keyBytes) != 32 {
		return nil, fmt.Errorf("ENCRYPTION_MASTER_KEY must be exactly 32 bytes, got %d", len(keyBytes))
	}

	return &cfg, nil
}

func (c *Config) GetEncryptionKey() ([]byte, error) {
	raw := strings.TrimSpace(c.Security.EncryptionMasterKey)
	if len(raw) == 64 {
		decoded, err := hex.DecodeString(raw)
		if err == nil && len(decoded) == 32 {
			return decoded, nil
		}
	}
	if len(raw) == 32 {
		return []byte(raw), nil
	}
	return nil, fmt.Errorf("key length must be 32 bytes raw or 64 hex characters, got length %d", len(raw))
}

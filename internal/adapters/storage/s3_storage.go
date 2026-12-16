package storage

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/DidinSalahudin/service-distribution/internal/config"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type S3Storage struct {
	client *minio.Client
	cfg    config.Config
}

func NewS3Storage(cfg config.Config) (*S3Storage, error) {
	endpoint := strings.TrimPrefix(cfg.Storage.Endpoint, "http://")
	endpoint = strings.TrimPrefix(endpoint, "https://")

	client, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.Storage.AccessKey, cfg.Storage.SecretKey, ""),
		Secure: cfg.Storage.UseSSL,
	})
	if err != nil {
		return nil, fmt.Errorf("init minio client: %w", err)
	}

	return &S3Storage{
		client: client,
		cfg:    cfg,
	}, nil
}

// GetObjectStream returns an io.ReadCloser for streaming video, along with its content length and content type.
func (s *S3Storage) GetObjectStream(ctx context.Context, bucket, key string) (io.ReadCloser, int64, string, error) {
	obj, err := s.client.GetObject(ctx, bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, 0, "", fmt.Errorf("get object stream: %w", err)
	}

	stat, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		return nil, 0, "", fmt.Errorf("stat object: %w", err)
	}

	contentType := stat.ContentType
	if contentType == "" {
		contentType = "video/mp4"
	}

	return obj, stat.Size, contentType, nil
}

// HealthCheck verifies S3 storage connectivity.
func (s *S3Storage) HealthCheck(ctx context.Context) error {
	_, err := s.client.BucketExists(ctx, s.cfg.Storage.BucketClips)
	if err != nil {
		return fmt.Errorf("storage health check: %w", err)
	}
	return nil
}

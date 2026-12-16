package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/analytics"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/postgres"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/queue"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/storage"
	"github.com/DidinSalahudin/service-distribution/internal/config"
	internalhttp "github.com/DidinSalahudin/service-distribution/internal/handler/http"
	"github.com/DidinSalahudin/service-distribution/internal/pkg/activitylog"
	"github.com/DidinSalahudin/service-distribution/internal/pkg/logger"
	"github.com/DidinSalahudin/service-distribution/internal/services"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load configuration", slog.String("error", err.Error()))
		os.Exit(1)
	}

	appLogger := logger.New(cfg.API.Env)
	slog.SetDefault(appLogger)
	appLogger.Info("starting service-distribution API",
		slog.Int("port", cfg.API.Port),
		slog.String("env", cfg.API.Env),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. PostgreSQL Connection Pool
	pgxConfig, err := pgxpool.ParseConfig(cfg.Database.URL)
	if err != nil {
		appLogger.Error("failed to parse postgres config", slog.String("error", err.Error()))
		os.Exit(1)
	}
	pgxConfig.MaxConns = 25
	pgxConfig.MinConns = 2

	dbPool, err := pgxpool.NewWithConfig(ctx, pgxConfig)
	if err != nil {
		appLogger.Error("failed to connect to postgres", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer dbPool.Close()

	if err := dbPool.Ping(ctx); err != nil {
		appLogger.Error("postgres ping failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
	appLogger.Info("connected to postgres (distribution_db)")

	// 2. Encryption Vault (AES-256-GCM)
	vault, err := crypto.NewVault(cfg.Security.EncryptionMasterKey)
	if err != nil {
		appLogger.Error("failed to initialize encryption vault", slog.String("error", err.Error()))
		os.Exit(1)
	}

	// 3. Object Storage (MinIO / S3)
	s3Storage, err := storage.NewS3Storage(*cfg)
	if err != nil {
		appLogger.Error("failed to initialize object storage", slog.String("error", err.Error()))
		os.Exit(1)
	}

	// 4. Publisher Factory
	pubFactory := publisher.NewFactoryFromConfig(cfg, nil)

	// 5. Asynq Queue Client (Redis DB 2)
	queueClient := queue.NewClientFromRedis(cfg.Redis.Addr, cfg.Redis.DB)
	defer func() {
		_ = queueClient.Close()
	}()

	// 6. Centralized Activity Log Shipper
	logShipper := activitylog.NewShipper(activitylog.Options{
		CMSCoreURL:     cfg.GetCMSCoreLogURL(),
		InternalAPIKey: cfg.Observability.InternalAPIKey,
		ServiceName:    "service-distribution",
		StdLogger:      appLogger,
	})

	// 7. Repositories & Analytics Services
	accountRepo := postgres.NewAccountRepository(dbPool)
	pubRepo := postgres.NewPublicationRepository(dbPool)
	metricsRepo := postgres.NewMetricsRepository(dbPool)
	metricsFetchers := analytics.NewFetcherRegistry(nil)
	metricsSyncSvc := services.NewMetricsSyncService(
		metricsRepo,
		accountRepo,
		vault,
		pubFactory,
		metricsFetchers,
		logShipper,
		appLogger,
	)

	// 8. Fiber HTTP App
	app := internalhttp.BuildApp(internalhttp.AppDependencies{
		Config:         cfg,
		AccountRepo:    accountRepo,
		PubRepo:        pubRepo,
		MetricsRepo:    metricsRepo,
		MetricsSyncSvc: metricsSyncSvc,
		Factory:        pubFactory,
		QueueClient:    queueClient,
		Storage:        s3Storage,
		Vault:          vault,
		DB:             dbPool,
		LogShipper:     logShipper,
	})

	// Graceful Shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)

	go func() {
		addr := fmt.Sprintf(":%d", cfg.API.Port)
		if err := app.Listen(addr); err != nil {
			appLogger.Info("http server shut down", slog.String("error", err.Error()))
		}
	}()

	<-quit
	appLogger.Info("shutting down API server gracefully...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if err := app.ShutdownWithContext(shutdownCtx); err != nil {
		appLogger.Error("error during server shutdown", slog.String("error", err.Error()))
	}
	if err := logShipper.Shutdown(shutdownCtx); err != nil {
		appLogger.Warn("activitylog shipper shutdown incomplete", slog.String("error", err.Error()))
	}
	appLogger.Info("service-distribution API stopped")
}

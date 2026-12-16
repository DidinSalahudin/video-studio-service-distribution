package main

import (
	"context"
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
	"github.com/DidinSalahudin/service-distribution/internal/adapters/webhook"
	"github.com/DidinSalahudin/service-distribution/internal/config"
	"github.com/DidinSalahudin/service-distribution/internal/handler/worker"
	"github.com/DidinSalahudin/service-distribution/internal/pkg/activitylog"
	"github.com/DidinSalahudin/service-distribution/internal/pkg/logger"
	"github.com/DidinSalahudin/service-distribution/internal/services"
	"github.com/hibiken/asynq"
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
	appLogger.Info("starting service-distribution Worker",
		slog.String("redis_addr", cfg.Redis.Addr),
		slog.Int("redis_db", cfg.Redis.DB),
		slog.Int("concurrency", cfg.Redis.Concurrency),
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

	// 3. Object Storage
	s3Storage, err := storage.NewS3Storage(*cfg)
	if err != nil {
		appLogger.Error("failed to initialize object storage", slog.String("error", err.Error()))
		os.Exit(1)
	}

	// 4. Publisher Factory
	pubFactory := publisher.NewFactoryFromConfig(cfg, nil)

	// 5. Asynq Queue Client
	queueClient := queue.NewClientFromRedis(cfg.Redis.Addr, cfg.Redis.DB)
	defer func() {
		_ = queueClient.Close()
	}()

	// 6. Webhook Notifier & Centralized Activity Log Shipper
	notifier := webhook.NewNotifier(cfg.Security.CMSWebhookURL, cfg.Security.WebhookSecret, nil)
	logShipper := activitylog.NewShipper(activitylog.Options{
		CMSCoreURL:     cfg.GetCMSCoreLogURL(),
		InternalAPIKey: cfg.Observability.InternalAPIKey,
		ServiceName:    "service-distribution",
		StdLogger:      appLogger,
	})

	// 7. Repositories & Services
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

	// 8. Handlers
	publishHandler := worker.NewPublishTaskHandler(
		pubRepo,
		accountRepo,
		s3Storage,
		pubFactory,
		queueClient,
		notifier,
		vault,
		cfg.Storage.BucketClips,
		appLogger,
	).WithShipper(logShipper)

	tokenRefreshHandler := worker.NewTokenRefreshHandler(
		accountRepo,
		pubFactory,
		vault,
		queueClient,
		appLogger,
	)

	syncInterval := time.Duration(cfg.Observability.MetricsSyncIntervalMinutes) * time.Minute
	if syncInterval <= 0 {
		syncInterval = 30 * time.Minute
	}
	staleHours := time.Duration(cfg.Observability.MetricsSyncStaleHours) * time.Hour
	if staleHours <= 0 {
		staleHours = 6 * time.Hour
	}
	metricsWorker := worker.NewMetricsSyncWorker(metricsSyncSvc, logShipper, appLogger, staleHours, 50)

	// 9. Asynq Server & ServeMux
	asynqServer := queue.NewServer(queue.ServerConfig{
		RedisAddr:   cfg.Redis.Addr,
		RedisDB:     cfg.Redis.DB,
		Concurrency: cfg.Redis.Concurrency,
		Logger:      appLogger,
	})

	mux := asynq.NewServeMux()
	mux.HandleFunc(queue.TypePublishExecute, publishHandler.HandlePublishExecute)
	mux.HandleFunc(queue.TypePublishSchedule, publishHandler.HandlePublishSchedule)
	mux.HandleFunc(queue.TypeTokenRefresh, tokenRefreshHandler.HandleTokenRefresh)

	// Periodic Proactive Token Sweeper (Every 5 minutes)
	stopSweep := make(chan struct{})
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				sweepCtx, sweepCancel := context.WithTimeout(context.Background(), 30*time.Second)
				count, err := tokenRefreshHandler.SweepExpiringAccounts(sweepCtx)
				sweepCancel()
				if err != nil {
					appLogger.Error("proactive token sweep failed", slog.String("error", err.Error()))
				} else if count > 0 {
					appLogger.Info("scheduled proactive token refreshes", slog.Int("count", count))
				}
			case <-stopSweep:
				return
			}
		}
	}()

	// Periodic Metrics Sync Ticker
	stopMetricsSync := make(chan struct{})
	go func() {
		ticker := time.NewTicker(syncInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				syncCtx, syncCancel := context.WithTimeout(context.Background(), 2*time.Minute)
				_, _ = metricsWorker.SyncOnce(syncCtx)
				syncCancel()
			case <-stopMetricsSync:
				return
			}
		}
	}()

	// Graceful Shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)

	go func() {
		if err := asynqServer.Run(mux); err != nil {
			appLogger.Error("asynq server error", slog.String("error", err.Error()))
		}
	}()

	<-quit
	appLogger.Info("shutting down worker...")
	close(stopSweep)
	close(stopMetricsSync)
	asynqServer.Shutdown()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := logShipper.Shutdown(shutdownCtx); err != nil {
		appLogger.Warn("activitylog shipper shutdown incomplete", slog.String("error", err.Error()))
	}
	appLogger.Info("service-distribution Worker stopped")
}

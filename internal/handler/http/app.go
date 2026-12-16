package http

import (
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/queue"
	"github.com/DidinSalahudin/service-distribution/internal/config"
	domainanalytics "github.com/DidinSalahudin/service-distribution/internal/domain/analytics"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/middleware"
	"github.com/DidinSalahudin/service-distribution/internal/pkg/activitylog"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
)

type AppDependencies struct {
	Config      *config.Config
	AccountRepo interface {
		OAuthAccountRepo
		AccountStore
		PublicationAccountResolver
	}
	PubRepo          PublicationStore
	MetricsRepo      domainanalytics.Repository
	MetricsSyncSvc   MetricsSyncExecutor
	Factory          *publisher.Factory
	QueueClient      *queue.Client
	Storage          StorageHealthChecker
	Vault            *crypto.Vault
	DB               DatabasePinger
	LogShipper       *activitylog.Shipper
}

func BuildApp(deps AppDependencies) *fiber.App {
	app := fiber.New(fiber.Config{
		AppName:      "Video Studio Distribution API",
		ServerHeader: "VideoStudio-Distribution/1.0",
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
	})

	// Middlewares
	app.Use(recover.New())
	app.Use(logger.New(logger.Config{
		Format: "[${time}] ${status} - ${latency} ${method} ${path}\n",
	}))
	app.Use(cors.New(cors.Config{
		AllowOrigins:     "*",
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization, X-Workspace-ID, X-Trace-ID, X-Request-ID",
		AllowMethods:     "GET, POST, PUT, PATCH, DELETE, OPTIONS",
		ExposeHeaders:    "X-Trace-ID, Content-Disposition",
		AllowCredentials: false,
	}))
	app.Use(middleware.NewActivityLoggingMiddleware(deps.LogShipper))

	// Rate limiter (100 req/min per IP)
	rateLimiter := middleware.NewMemoryRateLimiter(100, time.Minute)
	app.Use(rateLimiter.Middleware())

	// Handlers
	healthHandler := NewHealthHandler(deps.DB, deps.Storage)
	oauthHandler := NewOAuthHandler(deps.AccountRepo, deps.Factory, deps.Vault, deps.Config.API.PublicBaseURL)
	accountHandler := NewAccountHandler(deps.AccountRepo)
	pubHandler := NewPublicationHandler(deps.PubRepo, deps.AccountRepo, deps.QueueClient).
		WithCMSBaseURL(deps.Config.GetCMSBaseURL()).
		WithShipper(deps.LogShipper)
	analyticsHandler := NewAnalyticsHandler(deps.MetricsRepo, deps.MetricsSyncSvc)
	docsHandler := NewDocsHandler(deps.Config.Docs.SpecPath)

	// Swagger Docs
	docsHandler.Mount(app, *deps.Config)

	// Healthcheck
	app.Get("/health", healthHandler.Check)
	app.Get("/api/v1/health", healthHandler.Check)

	// JWT Auth Middleware for API routes
	api := app.Group("/api/v1")
	api.Use(middleware.NewAuthMiddleware(deps.Config.Security.JWTSecret))

	// OAuth routes
	api.Get("/oauth/:platform/auth-url", oauthHandler.GenerateAuthURL)
	api.Get("/oauth/:platform/callback", oauthHandler.HandleCallback)

	// Social Accounts routes
	api.Get("/accounts", accountHandler.ListAccounts)
	api.Get("/accounts/:id", accountHandler.GetAccount)
	api.Delete("/accounts/:id", accountHandler.DeleteAccount)

	// Publications static routes MUST be registered BEFORE /:id!
	api.Get("/publications/by-clips", pubHandler.GetByClips)
	api.Post("/publications/batch", pubHandler.BatchCreatePublications)
	api.Get("/publications/analytics/summary", analyticsHandler.GetSummary)
	api.Post("/publications/sync-metrics", analyticsHandler.SyncAll)

	// Publications CRUD & Analytics routes
	api.Post("/publications", pubHandler.CreatePublication)
	api.Get("/publications", pubHandler.ListPublications)
	api.Get("/publications/:id", pubHandler.GetPublication)
	api.Post("/publications/:id/retry", pubHandler.RetryPublication)
	api.Delete("/publications/:id", pubHandler.CancelPublication)
	api.Post("/publications/:id/sync-metrics", analyticsHandler.SyncOne)
	api.Get("/publications/:id/analytics", analyticsHandler.GetByPublicationID)
	api.Patch("/publications/:id/metrics/manual", analyticsHandler.UpdateManualMetrics)

	return app
}

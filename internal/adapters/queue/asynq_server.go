package queue

import (
	"context"
	"log/slog"

	"github.com/hibiken/asynq"
)

type Server struct {
	server *asynq.Server
	logger *slog.Logger
}

type ServerConfig struct {
	RedisAddr   string
	RedisDB     int
	Concurrency int
	Logger      *slog.Logger
}

func NewServer(cfg ServerConfig) *Server {
	concurrency := cfg.Concurrency
	if concurrency <= 0 {
		concurrency = 5
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	asynqConfig := asynq.Config{
		Concurrency: concurrency,
		Queues: map[string]int{
			QueueCritical: 6,
			QueueDefault:  3,
			QueueLow:      1,
		},
		ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, task *asynq.Task, err error) {
			logger.Error("asynq task error",
				slog.String("type", task.Type()),
				slog.String("payload", string(task.Payload())),
				slog.String("error", err.Error()),
			)
		}),
	}

	srv := asynq.NewServer(
		asynq.RedisClientOpt{
			Addr: cfg.RedisAddr,
			DB:   cfg.RedisDB,
		},
		asynqConfig,
	)

	return &Server{
		server: srv,
		logger: logger,
	}
}

func (s *Server) Run(mux *asynq.ServeMux) error {
	return s.server.Run(mux)
}

func (s *Server) Start(mux *asynq.ServeMux) error {
	return s.server.Start(mux)
}

func (s *Server) Stop() {
	if s.server != nil {
		s.server.Stop()
	}
}

func (s *Server) Shutdown() {
	if s.server != nil {
		s.server.Shutdown()
	}
}

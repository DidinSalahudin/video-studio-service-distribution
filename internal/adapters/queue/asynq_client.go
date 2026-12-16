package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

const (
	TypePublishExecute  = "publish:execute"
	TypePublishSchedule = "publish:schedule"
	TypeTokenRefresh    = "token:refresh"

	QueueCritical = "critical"
	QueueDefault  = "default"
	QueueLow      = "low"
)

type PublishExecutePayload struct {
	PublicationID uuid.UUID `json:"publication_id"`
	TargetID      uuid.UUID `json:"target_id"`
	TraceID       string    `json:"trace_id,omitempty"`
}

type PublishSchedulePayload struct {
	PublicationID uuid.UUID `json:"publication_id"`
	TraceID       string    `json:"trace_id,omitempty"`
}

type TokenRefreshPayload struct {
	AccountID uuid.UUID `json:"account_id"`
}

type Client struct {
	client *asynq.Client
}

func NewClient(client *asynq.Client) *Client {
	return &Client{client: client}
}

func NewClientFromRedis(redisAddr string, redisDB int) *Client {
	client := asynq.NewClient(asynq.RedisClientOpt{
		Addr: redisAddr,
		DB:   redisDB,
	})
	return &Client{client: client}
}

func (c *Client) Close() error {
	if c.client != nil {
		return c.client.Close()
	}
	return nil
}

func (c *Client) EnqueuePublishExecute(ctx context.Context, publicationID, targetID uuid.UUID, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	return c.EnqueuePublishExecuteWithTrace(ctx, publicationID, targetID, "", opts...)
}

func (c *Client) EnqueuePublishExecuteWithTrace(ctx context.Context, publicationID, targetID uuid.UUID, traceID string, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	payload, err := json.Marshal(PublishExecutePayload{
		PublicationID: publicationID,
		TargetID:      targetID,
		TraceID:       strings.TrimSpace(traceID),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal publish payload: %w", err)
	}

	task := asynq.NewTask(TypePublishExecute, payload)
	defaultOpts := []asynq.Option{
		asynq.Queue(QueueDefault),
		asynq.MaxRetry(3),
		asynq.Timeout(10 * time.Minute),
	}
	mergedOpts := append(defaultOpts, opts...)

	return c.client.EnqueueContext(ctx, task, mergedOpts...)
}

func (c *Client) EnqueueScheduledPublish(ctx context.Context, publicationID uuid.UUID, scheduledAt time.Time) (*asynq.TaskInfo, error) {
	return c.EnqueueScheduledPublishWithTrace(ctx, publicationID, scheduledAt, "")
}

func (c *Client) EnqueueScheduledPublishWithTrace(ctx context.Context, publicationID uuid.UUID, scheduledAt time.Time, traceID string) (*asynq.TaskInfo, error) {
	payload, err := json.Marshal(PublishSchedulePayload{
		PublicationID: publicationID,
		TraceID:       strings.TrimSpace(traceID),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal scheduled payload: %w", err)
	}

	task := asynq.NewTask(TypePublishSchedule, payload)
	opts := []asynq.Option{
		asynq.Queue(QueueDefault),
		asynq.ProcessAt(scheduledAt),
		asynq.MaxRetry(3),
		asynq.Timeout(10 * time.Minute),
	}

	return c.client.EnqueueContext(ctx, task, opts...)
}

func (c *Client) EnqueueTokenRefresh(ctx context.Context, accountID uuid.UUID) (*asynq.TaskInfo, error) {
	payload, err := json.Marshal(TokenRefreshPayload{
		AccountID: accountID,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal token refresh payload: %w", err)
	}

	task := asynq.NewTask(TypeTokenRefresh, payload)
	opts := []asynq.Option{
		asynq.Queue(QueueLow),
		asynq.MaxRetry(2),
		asynq.Timeout(2 * time.Minute),
	}

	return c.client.EnqueueContext(ctx, task, opts...)
}

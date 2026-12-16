package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/queue"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/webhook"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	domainpub "github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/pkg/activitylog"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type StorageStreamer interface {
	GetObjectStream(ctx context.Context, bucket, key string) (io.ReadCloser, int64, string, error)
}

type PublicationRepository interface {
	GetPublicationByID(ctx context.Context, workspaceID, id uuid.UUID) (*publication.Publication, error)
	GetTargetByID(ctx context.Context, id uuid.UUID) (*publication.PublicationTarget, error)
	ListTargetsByPublication(ctx context.Context, publicationID uuid.UUID) ([]publication.PublicationTarget, error)
	UpdateTargetStatus(ctx context.Context, id uuid.UUID, status publication.TargetStatus, postID, postURL, errMessage *string) error
	IncrementTargetRetry(ctx context.Context, id uuid.UUID) error
	UpdatePublicationStatus(ctx context.Context, id uuid.UUID, status publication.PublicationStatus) error
	AppendLog(ctx context.Context, log *publication.PublicationLog) error
}

type AccountRepository interface {
	GetAccountByID(ctx context.Context, workspaceID, id uuid.UUID) (*account.SocialAccount, error)
	UpdateTokens(ctx context.Context, id uuid.UUID, accessTokenEnc, refreshTokenEnc []byte, expiresAt *time.Time) error
}

type PublishTaskHandler struct {
	pubRepo     PublicationRepository
	accountRepo AccountRepository
	storage     StorageStreamer
	factory     *publisher.Factory
	queueClient *queue.Client
	notifier    *webhook.Notifier
	vault       *crypto.Vault
	shipper     *activitylog.Shipper
	clipsBucket string
	logger      *slog.Logger
}

func NewPublishTaskHandler(
	pubRepo PublicationRepository,
	accountRepo AccountRepository,
	storage StorageStreamer,
	factory *publisher.Factory,
	queueClient *queue.Client,
	notifier *webhook.Notifier,
	vault *crypto.Vault,
	clipsBucket string,
	logger *slog.Logger,
) *PublishTaskHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &PublishTaskHandler{
		pubRepo:     pubRepo,
		accountRepo: accountRepo,
		storage:     storage,
		factory:     factory,
		queueClient: queueClient,
		notifier:    notifier,
		vault:       vault,
		clipsBucket: clipsBucket,
		logger:      logger,
	}
}

func (h *PublishTaskHandler) WithShipper(shipper *activitylog.Shipper) *PublishTaskHandler {
	h.shipper = shipper
	return h
}

type storageCandidate struct {
	bucket string
	key    string
}

func resolveStorageCandidates(videoURL *string, defaultBucket string, clipID uuid.UUID) []storageCandidate {
	var candidates []storageCandidate
	seen := make(map[string]struct{})
	add := func(bucket, key string) {
		bucket = strings.TrimSpace(bucket)
		key = strings.TrimLeft(strings.TrimSpace(key), "/")
		if bucket == "" || key == "" {
			return
		}
		k := bucket + "\x00" + key
		if _, exists := seen[k]; exists {
			return
		}
		seen[k] = struct{}{}
		candidates = append(candidates, storageCandidate{bucket: bucket, key: key})
	}

	if videoURL != nil {
		raw := strings.TrimSpace(*videoURL)
		if raw != "" {
			pathPart := raw
			if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
				if parsed, err := url.Parse(raw); err == nil {
					pathPart = parsed.Path
				}
			}
			pathPart = strings.TrimLeft(pathPart, "/")
			pathPart = strings.TrimPrefix(pathPart, "storage/")

			if defaultBucket != "" && strings.HasPrefix(pathPart, defaultBucket+"/") {
				add(defaultBucket, strings.TrimPrefix(pathPart, defaultBucket+"/"))
			} else if idx := strings.Index(pathPart, "/"); idx > 0 {
				firstSeg := pathPart[:idx]
				rest := pathPart[idx+1:]
				if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
					add(firstSeg, rest)
				}
				add(defaultBucket, pathPart)
			} else {
				add(defaultBucket, pathPart)
			}
		}
	}

	add(defaultBucket, fmt.Sprintf("%s.mp4", clipID))
	add(defaultBucket, clipID.String())

	return candidates
}

func (h *PublishTaskHandler) HandlePublishExecute(ctx context.Context, t *asynq.Task) error {
	var payload queue.PublishExecutePayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal payload: %w", err)
	}
	traceID := strings.TrimSpace(payload.TraceID)
	if traceID == "" {
		traceID = uuid.NewString()
	}

	target, err := h.pubRepo.GetTargetByID(ctx, payload.TargetID)
	if err != nil {
		return fmt.Errorf("get target %s: %w", payload.TargetID, err)
	}

	if target.Status == publication.TargetPublished {
		h.logger.Info("target already published, skipping", slog.String("target_id", target.ID.String()))
		return nil
	}

	pub, err := h.pubRepo.GetPublicationByID(ctx, uuid.Nil, target.PublicationID)
	if err != nil {
		return fmt.Errorf("get publication %s: %w", target.PublicationID, err)
	}

	acc, err := h.accountRepo.GetAccountByID(ctx, uuid.Nil, target.SocialAccountID)
	if err != nil {
		return fmt.Errorf("get social account %s: %w", target.SocialAccountID, err)
	}

	// 1. Resolve Publisher
	pubAdapter, err := h.factory.Get(target.Platform)
	if err != nil {
		return h.failTargetWithStage(ctx, pub, target, traceID, "platform_publish", "PUBLISHER_UNAVAILABLE", time.Now(), fmt.Errorf("publisher not available: %w", err))
	}

	// 2. Decrypt Access Token
	accessToken, err := h.vault.Decrypt(acc.AccessTokenEnc)
	if err != nil {
		return h.failTargetWithStage(ctx, pub, target, traceID, "oauth_token_refresh", "TOKEN_DECRYPT_FAILED", time.Now(), fmt.Errorf("decrypt access token: %w", err))
	}

	// Check token expiration & proactive refresh
	if acc.TokenExpiresAt != nil && time.Now().After(*acc.TokenExpiresAt) && len(acc.RefreshTokenEnc) > 0 {
		refreshStarted := time.Now()
		refreshToken, decErr := h.vault.Decrypt(acc.RefreshTokenEnc)
		if decErr != nil {
			h.emitPublishStage(pub, target, traceID, "oauth_token_refresh", "WARN", "FAILED", "TOKEN_REFRESH_DECRYPT_FAILED", refreshStarted, decErr.Error(), nil)
		} else {
			tokenRes, refErr := pubAdapter.RefreshToken(ctx, refreshToken)
			if refErr != nil {
				h.emitPublishStage(pub, target, traceID, "oauth_token_refresh", "WARN", "FAILED", "OAUTH_TOKEN_REFRESH_FAILED", refreshStarted, refErr.Error(), nil)
			} else {
				accessToken = tokenRes.AccessToken
				newAccessEnc, _ := h.vault.Encrypt(tokenRes.AccessToken)
				var newRefreshEnc []byte
				if tokenRes.RefreshToken != "" {
					newRefreshEnc, _ = h.vault.Encrypt(tokenRes.RefreshToken)
				} else {
					newRefreshEnc = acc.RefreshTokenEnc
				}
				newExpiry := time.Now().Add(tokenRes.ExpiresIn)
				_ = h.accountRepo.UpdateTokens(ctx, acc.ID, newAccessEnc, newRefreshEnc, &newExpiry)
				h.emitPublishStage(pub, target, traceID, "oauth_token_refresh", "INFO", "SUCCESS", "", refreshStarted, fmt.Sprintf("OAuth token refreshed for %s", target.Platform), nil)
			}
		}
	}

	// 3. Mark target UPLOADING and append log
	_ = h.pubRepo.UpdateTargetStatus(ctx, target.ID, publication.TargetUploading, nil, nil, nil)
	_ = h.pubRepo.AppendLog(ctx, &publication.PublicationLog{
		PublicationTargetID: target.ID,
		Level:               publication.LogInfo,
		Message:             fmt.Sprintf("Started upload to %s (%s)", target.Platform, acc.AccountName),
	})

	// 4. Stream video binary from Object Storage
	dlStarted := time.Now()
	candidates := resolveStorageCandidates(pub.VideoURL, h.clipsBucket, pub.ClipID)
	var (
		reader      io.ReadCloser
		size        int64
		contentType string
		lastErr     error
	)
	for _, cand := range candidates {
		reader, size, contentType, lastErr = h.storage.GetObjectStream(ctx, cand.bucket, cand.key)
		if lastErr == nil {
			h.logger.Info("resolved clip object in storage",
				slog.String("publication_id", pub.ID.String()),
				slog.String("bucket", cand.bucket),
				slog.String("key", cand.key),
				slog.Int64("size_bytes", size),
			)
			h.emitPublishStage(pub, target, traceID, "minio_download", "INFO", "SUCCESS", "", dlStarted, "Clip stream resolved from object storage", map[string]any{
				"bucket":     cand.bucket,
				"key":        cand.key,
				"size_bytes": size,
			})
			break
		}
	}
	if lastErr != nil || reader == nil {
		return h.failTargetWithStage(ctx, pub, target, traceID, "minio_download", "MINIO_STREAM_FAILED", dlStarted, fmt.Errorf("fetch video stream from storage: %w", lastErr))
	}
	defer func() {
		_ = reader.Close()
	}()

	// 5. Execute Platform Upload
	uploadStarted := time.Now()
	uploadStage := "platform_publish"
	if target.Platform == account.PlatformYouTube {
		uploadStage = "youtube_resumable_upload"
	}

	uploadRes, err := pubAdapter.PublishVideo(ctx, domainpub.PublishVideoRequest{
		TargetID:       target.ID,
		AccessToken:    accessToken,
		Title:          pub.Title,
		Description:    pub.Description,
		Hashtags:       pub.Hashtags,
		VideoReader:    reader,
		VideoSizeBytes: size,
		ContentType:    contentType,
		IsShorts:       true, // Default 9:16 vertical clip
		Config:         target.PlatformSpecificConfig,
	})

	if err != nil {
		errCode := classifyPublishErrorCode(target.Platform, err)
		return h.failTargetWithStage(ctx, pub, target, traceID, uploadStage, errCode, uploadStarted, err)
	}

	// 6. Record Success
	_ = h.pubRepo.UpdateTargetStatus(ctx, target.ID, publication.TargetPublished, &uploadRes.PlatformPostID, &uploadRes.PlatformPostURL, nil)
	_ = h.pubRepo.AppendLog(ctx, &publication.PublicationLog{
		PublicationTargetID: target.ID,
		Level:               publication.LogInfo,
		Message:             fmt.Sprintf("Published successfully to %s: %s", target.Platform, uploadRes.PlatformPostURL),
		Metadata: map[string]interface{}{
			"platform_post_id":  uploadRes.PlatformPostID,
			"platform_post_url": uploadRes.PlatformPostURL,
		},
	})
	h.emitPublishStage(pub, target, traceID, uploadStage, "INFO", "SUCCESS", "", uploadStarted,
		fmt.Sprintf("Published successfully to %s", target.Platform),
		map[string]any{
			"platform_post_id":  uploadRes.PlatformPostID,
			"platform_post_url": uploadRes.PlatformPostURL,
		},
	)

	// 7. Re-evaluate overall publication status
	return h.syncOverallStatus(ctx, pub)
}

func (h *PublishTaskHandler) failTargetWithStage(
	ctx context.Context,
	pub *publication.Publication,
	target *publication.PublicationTarget,
	traceID string,
	stage string,
	errCode string,
	started time.Time,
	err error,
) error {
	h.emitPublishStage(pub, target, traceID, stage, "ERROR", "FAILED", errCode, started, err.Error(), nil)
	return h.failTarget(ctx, pub, target, err)
}

func (h *PublishTaskHandler) emitPublishStage(
	pub *publication.Publication,
	target *publication.PublicationTarget,
	traceID string,
	stage string,
	level string,
	status string,
	errCode string,
	started time.Time,
	msg string,
	extraMeta map[string]any,
) {
	if h.shipper == nil || pub == nil || target == nil {
		return
	}
	durMs := int(time.Since(started).Milliseconds())
	wsID := pub.WorkspaceID
	meta := map[string]any{
		"publication_target_id": target.ID.String(),
		"platform":              string(target.Platform),
		"clip_id":               pub.ClipID.String(),
	}
	for k, v := range extraMeta {
		meta[k] = v
	}
	ev := activitylog.ActivityEvent{
		TraceID:        traceID,
		WorkspaceID:    &wsID,
		ServiceName:    "service-distribution",
		Feature:        "distribution",
		Action:         "publication.execute",
		Stage:          stage,
		ResourceType:   "publication",
		ResourceID:     pub.ID.String(),
		ResourceLabel:  pub.Title,
		Level:          level,
		Status:         status,
		DurationMs:     &durMs,
		Message:        msg,
		ErrorCode:      errCode,
		SourceLocation: "service-distribution/internal/handler/worker/publish_task_handler.go:HandlePublishExecute",
		Metadata:       meta,
	}
	if level == "ERROR" || level == "WARN" {
		ev.ErrorDetail = msg
	}
	h.shipper.Emit(ev)
}

func classifyPublishErrorCode(platform account.Platform, err error) string {
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "quota"):
		return "YOUTUBE_QUOTA_EXCEEDED"
	case strings.Contains(lower, "401") || strings.Contains(lower, "unauthorized") || strings.Contains(lower, "token"):
		return "OAUTH_TOKEN_EXPIRED"
	case strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline"):
		return "PLATFORM_UPLOAD_TIMEOUT"
	case platform == account.PlatformYouTube:
		return "YOUTUBE_UPLOAD_FAILED"
	default:
		return "PLATFORM_UPLOAD_FAILED"
	}
}

func (h *PublishTaskHandler) failTarget(ctx context.Context, pub *publication.Publication, target *publication.PublicationTarget, err error) error {
	errMsg := err.Error()
	_ = h.pubRepo.IncrementTargetRetry(ctx, target.ID)
	_ = h.pubRepo.AppendLog(ctx, &publication.PublicationLog{
		PublicationTargetID: target.ID,
		Level:               publication.LogError,
		Message:             fmt.Sprintf("Upload to %s failed: %s", target.Platform, errMsg),
	})

	// Mark target FAILED
	_ = h.pubRepo.UpdateTargetStatus(ctx, target.ID, publication.TargetFailed, nil, nil, &errMsg)

	_ = h.syncOverallStatus(ctx, pub)
	return err
}

func (h *PublishTaskHandler) syncOverallStatus(ctx context.Context, pub *publication.Publication) error {
	targets, err := h.pubRepo.ListTargetsByPublication(ctx, pub.ID)
	if err != nil {
		return err
	}

	newStatus := publication.CalculateOverallStatus(targets)
	if newStatus != pub.Status {
		_ = h.pubRepo.UpdatePublicationStatus(ctx, pub.ID, newStatus)
		pub.Status = newStatus

		// If finished, send webhook notification
		if (newStatus == publication.StatusCompleted || newStatus == publication.StatusPartiallyFailed || newStatus == publication.StatusFailed) && h.notifier != nil {
			var summaries []webhook.TargetWebhookSummary
			for _, t := range targets {
				var postID, postURL, errStr string
				if t.PlatformPostID != nil {
					postID = *t.PlatformPostID
				}
				if t.PlatformPostURL != nil {
					postURL = *t.PlatformPostURL
				}
				if t.ErrorMessage != nil {
					errStr = *t.ErrorMessage
				}
				summaries = append(summaries, webhook.TargetWebhookSummary{
					TargetID:        t.ID,
					Platform:        t.Platform,
					Status:          t.Status,
					PlatformPostID:  postID,
					PlatformPostURL: postURL,
					ErrorMessage:    errStr,
				})
			}

			_ = h.notifier.Notify(ctx, webhook.WebhookPayload{
				PublicationID: pub.ID,
				ClipID:        pub.ClipID,
				WorkspaceID:   pub.WorkspaceID,
				Status:        newStatus,
				Targets:       summaries,
				CompletedAt:   time.Now(),
			})
		}
	}

	return nil
}

func (h *PublishTaskHandler) HandlePublishSchedule(ctx context.Context, t *asynq.Task) error {
	var payload queue.PublishSchedulePayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal scheduled payload: %w", err)
	}
	traceID := strings.TrimSpace(payload.TraceID)
	if traceID == "" {
		traceID = uuid.NewString()
	}

	pub, err := h.pubRepo.GetPublicationByID(ctx, uuid.Nil, payload.PublicationID)
	if err != nil {
		return fmt.Errorf("get publication %s: %w", payload.PublicationID, err)
	}

	if pub.Status == publication.StatusCancelled {
		h.logger.Info("scheduled publication was cancelled, aborting", slog.String("publication_id", pub.ID.String()))
		return nil
	}

	_ = h.pubRepo.UpdatePublicationStatus(ctx, pub.ID, publication.StatusProcessing)

	targets, err := h.pubRepo.ListTargetsByPublication(ctx, pub.ID)
	if err != nil {
		return fmt.Errorf("list targets for publication %s: %w", pub.ID, err)
	}

	for _, target := range targets {
		if target.Status == publication.TargetPending {
			if _, err := h.queueClient.EnqueuePublishExecuteWithTrace(ctx, pub.ID, target.ID, traceID); err != nil {
				h.logger.Error("failed to enqueue publish:execute for target",
					slog.String("target_id", target.ID.String()),
					slog.String("error", err.Error()),
				)
				if h.shipper != nil {
					wsID := pub.WorkspaceID
					h.shipper.Emit(activitylog.ActivityEvent{
						TraceID:        traceID,
						WorkspaceID:    &wsID,
						ServiceName:    "service-distribution",
						Feature:        "distribution",
						Action:         "publication.schedule_trigger",
						Stage:          "platform_publish",
						ResourceType:   "publication",
						ResourceID:     pub.ID.String(),
						ResourceLabel:  pub.Title,
						Level:          "ERROR",
						Status:         "FAILED",
						Message:        "Failed to enqueue scheduled target",
						ErrorCode:      "QUEUE_ENQUEUE_FAILED",
						ErrorDetail:    err.Error(),
						SourceLocation: "service-distribution/internal/handler/worker/publish_task_handler.go:HandlePublishSchedule",
					})
				}
			}
		}
	}

	return nil
}

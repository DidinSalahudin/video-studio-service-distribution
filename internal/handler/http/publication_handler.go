package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	nethttp "net/http"
	"strconv"
	"strings"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/queue"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/middleware"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/response"
	"github.com/DidinSalahudin/service-distribution/internal/pkg/activitylog"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

const MaxBatchPublications = 20

type PublicationStore interface {
	CreatePublication(ctx context.Context, pub *publication.Publication, targets []publication.PublicationTarget) error
	GetPublicationByID(ctx context.Context, workspaceID, id uuid.UUID) (*publication.Publication, error)
	GetPublicationDetail(ctx context.Context, workspaceID, id uuid.UUID) (*publication.Publication, []publication.PublicationTarget, []publication.PublicationLog, error)
	ListPublications(ctx context.Context, filter publication.PublicationFilter) ([]publication.Publication, int, error)
	ListSummariesByClipIDs(ctx context.Context, workspaceID uuid.UUID, clipIDs []uuid.UUID) (map[uuid.UUID]publication.ClipPublicationSummary, error)
	UpdatePublicationStatus(ctx context.Context, id uuid.UUID, status publication.PublicationStatus) error
	UpdatePublicationVideoURL(ctx context.Context, id uuid.UUID, videoURL string) error
	UpdateTargetStatus(ctx context.Context, id uuid.UUID, status publication.TargetStatus, postID, postURL, errMessage *string) error
	DeletePublication(ctx context.Context, workspaceID, id uuid.UUID) error
}

type PublicationAccountResolver interface {
	GetAccountByID(ctx context.Context, workspaceID, id uuid.UUID) (*account.SocialAccount, error)
}

type PublicationHandler struct {
	pubRepo     PublicationStore
	accountRepo PublicationAccountResolver
	queueClient *queue.Client
	shipper     *activitylog.Shipper
	cmsBaseURL  string
	httpClient  *nethttp.Client
}

func NewPublicationHandler(
	pubRepo PublicationStore,
	accountRepo PublicationAccountResolver,
	queueClient *queue.Client,
) *PublicationHandler {
	return &PublicationHandler{
		pubRepo:     pubRepo,
		accountRepo: accountRepo,
		queueClient: queueClient,
		httpClient:  &nethttp.Client{Timeout: 5 * time.Second},
	}
}

func (h *PublicationHandler) WithCMSBaseURL(baseURL string) *PublicationHandler {
	h.cmsBaseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	return h
}

func (h *PublicationHandler) WithShipper(shipper *activitylog.Shipper) *PublicationHandler {
	h.shipper = shipper
	return h
}

type CreatePublicationTargetInput struct {
	SocialAccountID        uuid.UUID              `json:"social_account_id"`
	PlatformSpecificConfig map[string]interface{} `json:"platform_specific_config"`
}

type CreatePublicationRequest struct {
	ClipID      uuid.UUID                      `json:"clip_id"`
	VideoURL    string                         `json:"video_url"`
	StorageKey  string                         `json:"storage_key"`
	Title       string                         `json:"title"`
	Description string                         `json:"description"`
	Hashtags    []string                       `json:"hashtags"`
	ScheduledAt *time.Time                     `json:"scheduled_at"`
	Targets     []CreatePublicationTargetInput `json:"targets"`
}

type BatchCreatePublicationsRequest struct {
	Items []CreatePublicationRequest `json:"items"`
}

type BatchCreateFailureItem struct {
	Index     int       `json:"index"`
	ClipID    uuid.UUID `json:"clip_id"`
	ErrorCode string    `json:"error_code"`
	Error     string    `json:"error"`
}

type cmsClipLookupResponse struct {
	OutputURL string `json:"output_url"`
	Data      *struct {
		OutputURL string `json:"output_url"`
	} `json:"data"`
}

func (h *PublicationHandler) resolveClipVideoURL(ctx context.Context, clipID uuid.UUID, authHeader, workspaceHeader string) string {
	if h.cmsBaseURL == "" || clipID == uuid.Nil || strings.TrimSpace(authHeader) == "" {
		return ""
	}
	client := h.httpClient
	if client == nil {
		client = &nethttp.Client{Timeout: 5 * time.Second}
	}

	reqURL := fmt.Sprintf("%s/api/v1/clips/%s", h.cmsBaseURL, clipID.String())
	req, err := nethttp.NewRequestWithContext(ctx, nethttp.MethodGet, reqURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", authHeader)
	if strings.TrimSpace(workspaceHeader) != "" {
		req.Header.Set("X-Workspace-ID", workspaceHeader)
	}

	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}

	var parsed cmsClipLookupResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return ""
	}
	if strings.TrimSpace(parsed.OutputURL) != "" {
		return strings.TrimSpace(parsed.OutputURL)
	}
	if parsed.Data != nil && strings.TrimSpace(parsed.Data.OutputURL) != "" {
		return strings.TrimSpace(parsed.Data.OutputURL)
	}
	return ""
}

func (h *PublicationHandler) createPublicationItem(
	ctx context.Context,
	wsID uuid.UUID,
	req CreatePublicationRequest,
	authHeader string,
	workspaceHeader string,
	traceID string,
) (*publication.Publication, int, string, string) {
	if req.ClipID == uuid.Nil {
		return nil, fiber.StatusBadRequest, "VALIDATION_ERROR", "clip_id is required"
	}
	if strings.TrimSpace(req.Title) == "" {
		return nil, fiber.StatusBadRequest, "VALIDATION_ERROR", "title is required"
	}
	if len(req.Targets) == 0 {
		return nil, fiber.StatusBadRequest, "VALIDATION_ERROR", "at least one publishing target is required"
	}

	isScheduled := req.ScheduledAt != nil && !req.ScheduledAt.IsZero()
	if isScheduled && req.ScheduledAt.Before(time.Now()) {
		return nil, fiber.StatusBadRequest, "VALIDATION_ERROR", "scheduled_at must be in the future"
	}

	pubStatus := publication.StatusProcessing
	if isScheduled {
		pubStatus = publication.StatusScheduled
	}

	videoRef := strings.TrimSpace(req.VideoURL)
	if videoRef == "" {
		videoRef = strings.TrimSpace(req.StorageKey)
	}
	if videoRef == "" {
		videoRef = h.resolveClipVideoURL(ctx, req.ClipID, authHeader, workspaceHeader)
	}
	var videoURLPtr *string
	if videoRef != "" {
		videoURLPtr = &videoRef
	}

	hashtags := req.Hashtags
	if hashtags == nil {
		hashtags = []string{}
	}

	pubID := uuid.New()
	now := time.Now()
	pub := &publication.Publication{
		ID:          pubID,
		WorkspaceID: wsID,
		ClipID:      req.ClipID,
		VideoURL:    videoURLPtr,
		Title:       req.Title,
		Description: req.Description,
		Hashtags:    hashtags,
		ScheduledAt: req.ScheduledAt,
		Status:      pubStatus,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	targets := make([]publication.PublicationTarget, 0, len(req.Targets))
	for _, tInput := range req.Targets {
		acc, err := h.accountRepo.GetAccountByID(ctx, wsID, tInput.SocialAccountID)
		if err != nil {
			return nil, fiber.StatusBadRequest, "VALIDATION_ERROR", "social account not found or access denied"
		}

		targets = append(targets, publication.PublicationTarget{
			ID:                     uuid.New(),
			PublicationID:          pubID,
			SocialAccountID:        acc.ID,
			Platform:               acc.Platform,
			PlatformSpecificConfig: tInput.PlatformSpecificConfig,
			Status:                 publication.TargetPending,
			CreatedAt:              now,
			UpdatedAt:              now,
		})
	}

	if err := h.pubRepo.CreatePublication(ctx, pub, targets); err != nil {
		return nil, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error()
	}

	if h.queueClient != nil {
		if isScheduled {
			_, _ = h.queueClient.EnqueueScheduledPublishWithTrace(ctx, pub.ID, *req.ScheduledAt, traceID)
		} else {
			for _, t := range targets {
				_, _ = h.queueClient.EnqueuePublishExecuteWithTrace(ctx, pub.ID, t.ID, traceID)
			}
		}
	}

	return pub, 0, "", ""
}

func (h *PublicationHandler) CreatePublication(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}

	var req CreatePublicationRequest
	if err := c.BodyParser(&req); err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid request body")
	}

	traceID := middleware.TraceID(c)
	pub, statusCode, errCode, errMsg := h.createPublicationItem(
		c.Context(),
		wsID,
		req,
		c.Get("Authorization"),
		c.Get("X-Workspace-ID"),
		traceID,
	)
	if statusCode != 0 {
		return response.JSONError(c, statusCode, errCode, errMsg)
	}

	if h.shipper != nil {
		h.shipper.Emit(activitylog.ActivityEvent{
			TraceID:       traceID,
			WorkspaceID:   &wsID,
			ServiceName:   "service-distribution",
			Feature:       "distribution",
			Action:        "publication.create",
			ResourceType:  "publication",
			ResourceID:    pub.ID.String(),
			ResourceLabel: pub.Title,
			Level:         "INFO",
			Status:        "SUCCESS",
			Message:       fmt.Sprintf("Publikasi dibuat (%s) dengan status %s", pub.Title, pub.Status),
		})
	}

	return response.JSONSuccess(c, fiber.StatusAccepted, fiber.Map{
		"data": pub,
	})
}

func (h *PublicationHandler) BatchCreatePublications(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}

	var req BatchCreatePublicationsRequest
	if err := c.BodyParser(&req); err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid request body")
	}
	if len(req.Items) == 0 {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "items must contain at least 1 publication")
	}
	if len(req.Items) > MaxBatchPublications {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", fmt.Sprintf("maximum %d items allowed per batch", MaxBatchPublications))
	}

	traceID := middleware.TraceID(c)
	authHeader := c.Get("Authorization")
	wsHeader := c.Get("X-Workspace-ID")

	created := make([]publication.Publication, 0, len(req.Items))
	failed := make([]BatchCreateFailureItem, 0)

	for i, item := range req.Items {
		pub, statusCode, errCode, errMsg := h.createPublicationItem(
			c.Context(),
			wsID,
			item,
			authHeader,
			wsHeader,
			traceID,
		)
		if statusCode != 0 {
			failed = append(failed, BatchCreateFailureItem{
				Index:     i,
				ClipID:    item.ClipID,
				ErrorCode: errCode,
				Error:     errMsg,
			})
			continue
		}
		created = append(created, *pub)
	}

	if h.shipper != nil {
		level := "INFO"
		status := "SUCCESS"
		if len(failed) > 0 && len(created) == 0 {
			level = "ERROR"
			status = "FAILED"
		} else if len(failed) > 0 {
			level = "WARN"
		}
		h.shipper.Emit(activitylog.ActivityEvent{
			TraceID:     traceID,
			WorkspaceID: &wsID,
			ServiceName: "service-distribution",
			Feature:     "distribution",
			Action:      "publication.batch_create",
			Level:       level,
			Status:      status,
			Message:     fmt.Sprintf("Batch publish selesai: %d berhasil, %d gagal", len(created), len(failed)),
			Metadata: map[string]any{
				"created_count": len(created),
				"failed_count":  len(failed),
			},
		})
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": fiber.Map{
			"created": created,
			"failed":  failed,
		},
	})
}

func (h *PublicationHandler) GetByClips(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}

	raw := strings.TrimSpace(c.Query("clip_ids"))
	if raw == "" {
		return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
			"data": map[string]publication.ClipPublicationSummary{},
		})
	}

	parts := strings.Split(raw, ",")
	seen := make(map[uuid.UUID]struct{}, len(parts))
	clipIDs := make([]uuid.UUID, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		id, err := uuid.Parse(trimmed)
		if err != nil {
			return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", fmt.Sprintf("invalid clip_id: %s", trimmed))
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		clipIDs = append(clipIDs, id)
	}

	if len(clipIDs) > 200 {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "maximum 200 clip_ids allowed")
	}

	summaries, err := h.pubRepo.ListSummariesByClipIDs(c.Context(), wsID, clipIDs)
	if err != nil {
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}

	out := make(map[string]publication.ClipPublicationSummary, len(clipIDs))
	for _, cid := range clipIDs {
		if s, ok := summaries[cid]; ok {
			if s.Targets == nil {
				s.Targets = []publication.ClipPublicationTargetSummary{}
			}
			out[cid.String()] = s
		} else {
			out[cid.String()] = publication.ClipPublicationSummary{
				ClipID:       cid,
				PublishState: publication.PublishStateUnpublished,
				Targets:      []publication.ClipPublicationTargetSummary{},
			}
		}
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": out,
	})
}

func (h *PublicationHandler) ListPublications(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}

	page, _ := strconv.Atoi(c.Query("page", "1"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
	if limit < 1 || limit > 100 {
		limit = 20
	}
	offset := (page - 1) * limit

	filter := publication.PublicationFilter{
		WorkspaceID: wsID,
		Limit:       limit,
		Offset:      offset,
	}

	if clipIDStr := c.Query("clip_id"); clipIDStr != "" {
		if clipID, err := uuid.Parse(clipIDStr); err == nil {
			filter.ClipID = &clipID
		}
	}

	if statusStr := c.Query("status"); statusStr != "" {
		st := publication.PublicationStatus(statusStr)
		filter.Status = &st
	}

	pubs, total, err := h.pubRepo.ListPublications(c.Context(), filter)
	if err != nil {
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}
	if pubs == nil {
		pubs = []publication.Publication{}
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": pubs,
		"meta": fiber.Map{
			"total": total,
			"page":  page,
			"limit": limit,
		},
	})
}

func (h *PublicationHandler) GetPublication(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}

	idParam := c.Params("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid publication id")
	}

	pub, targets, logs, err := h.pubRepo.GetPublicationDetail(c.Context(), wsID, id)
	if err != nil {
		if errors.Is(err, publication.ErrPublicationNotFound) {
			return response.JSONError(c, fiber.StatusNotFound, "NOT_FOUND", "publication not found")
		}
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}

	if targets == nil {
		targets = []publication.PublicationTarget{}
	}
	if logs == nil {
		logs = []publication.PublicationLog{}
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": fiber.Map{
			"publication": pub,
			"targets":     targets,
			"logs":        logs,
		},
	})
}

func (h *PublicationHandler) RetryPublication(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}

	idParam := c.Params("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid publication id")
	}

	pub, targets, _, err := h.pubRepo.GetPublicationDetail(c.Context(), wsID, id)
	if err != nil {
		if errors.Is(err, publication.ErrPublicationNotFound) {
			return response.JSONError(c, fiber.StatusNotFound, "NOT_FOUND", "publication not found")
		}
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}

	if pub.VideoURL == nil || strings.TrimSpace(*pub.VideoURL) == "" {
		if resolvedURL := h.resolveClipVideoURL(c.Context(), pub.ClipID, c.Get("Authorization"), c.Get("X-Workspace-ID")); resolvedURL != "" {
			if err := h.pubRepo.UpdatePublicationVideoURL(c.Context(), pub.ID, resolvedURL); err == nil {
				pub.VideoURL = &resolvedURL
			}
		}
	}

	traceID := middleware.TraceID(c)
	retriedCount := 0
	for _, t := range targets {
		if t.Status == publication.TargetFailed {
			_ = h.pubRepo.UpdateTargetStatus(c.Context(), t.ID, publication.TargetPending, nil, nil, nil)
			if h.queueClient != nil {
				_, _ = h.queueClient.EnqueuePublishExecuteWithTrace(c.Context(), pub.ID, t.ID, traceID)
			}
			retriedCount++
		}
	}

	if retriedCount > 0 {
		_ = h.pubRepo.UpdatePublicationStatus(c.Context(), pub.ID, publication.StatusProcessing)
	}

	return response.JSONSuccess(c, fiber.StatusAccepted, fiber.Map{
		"data": fiber.Map{
			"publication_id": pub.ID,
			"retried_count":  retriedCount,
		},
	})
}

func (h *PublicationHandler) CancelPublication(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}

	idParam := c.Params("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid publication id")
	}

	pub, err := h.pubRepo.GetPublicationByID(c.Context(), wsID, id)
	if err != nil {
		if errors.Is(err, publication.ErrPublicationNotFound) {
			return response.JSONError(c, fiber.StatusNotFound, "NOT_FOUND", "publication not found")
		}
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}

	if !pub.CanCancel() {
		return response.JSONError(c, fiber.StatusBadRequest, "CANNOT_CANCEL", "cannot cancel publication that is already processing or completed")
	}

	if err := h.pubRepo.UpdatePublicationStatus(c.Context(), pub.ID, publication.StatusCancelled); err != nil {
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}

	return c.SendStatus(fiber.StatusNoContent)
}

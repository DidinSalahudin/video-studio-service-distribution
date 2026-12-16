package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	"github.com/google/uuid"
)

type TargetWebhookSummary struct {
	TargetID        uuid.UUID                `json:"target_id"`
	Platform        account.Platform         `json:"platform"`
	Status          publication.TargetStatus `json:"status"`
	PlatformPostID  string                   `json:"platform_post_id,omitempty"`
	PlatformPostURL string                   `json:"platform_post_url,omitempty"`
	ErrorMessage    string                   `json:"error_message,omitempty"`
}

type WebhookPayload struct {
	PublicationID uuid.UUID                     `json:"publication_id"`
	ClipID        uuid.UUID                     `json:"clip_id"`
	WorkspaceID   uuid.UUID                     `json:"workspace_id"`
	Status        publication.PublicationStatus `json:"status"`
	Targets       []TargetWebhookSummary        `json:"targets"`
	CompletedAt   time.Time                     `json:"completed_at"`
}

type Notifier struct {
	webhookURL string
	secret     string
	httpClient *http.Client
}

func NewNotifier(webhookURL, secret string, httpClient *http.Client) *Notifier {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &Notifier{
		webhookURL: webhookURL,
		secret:     secret,
		httpClient: httpClient,
	}
}

func (n *Notifier) Notify(ctx context.Context, payload WebhookPayload) error {
	if n == nil || n.webhookURL == "" {
		// If notifier is nil or webhook URL is not configured, silently skip
		return nil
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal webhook payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.webhookURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("create webhook request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if n.secret != "" {
		sig := crypto.SignHMACSHA256(bodyBytes, n.secret)
		req.Header.Set("X-Distribution-Signature", fmt.Sprintf("sha256=%s", sig))
	}

	resp, err := n.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("execute webhook post: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("webhook endpoint returned HTTP %d: %s", resp.StatusCode, string(respBody))
	}

	return nil
}

package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/queue"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type TokenRefreshAccountRepo interface {
	GetAccountByID(ctx context.Context, workspaceID, id uuid.UUID) (*account.SocialAccount, error)
	ListExpiringAccounts(ctx context.Context, before time.Time, limit int) ([]account.SocialAccount, error)
	UpdateTokens(ctx context.Context, id uuid.UUID, accessTokenEnc, refreshTokenEnc []byte, expiresAt *time.Time) error
	UpdateStatus(ctx context.Context, id uuid.UUID, status account.AccountStatus) error
}

type TokenRefreshHandler struct {
	repo        TokenRefreshAccountRepo
	factory     *publisher.Factory
	vault       *crypto.Vault
	queueClient *queue.Client
	logger      *slog.Logger
}

func NewTokenRefreshHandler(
	repo TokenRefreshAccountRepo,
	factory *publisher.Factory,
	vault *crypto.Vault,
	queueClient *queue.Client,
	logger *slog.Logger,
) *TokenRefreshHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &TokenRefreshHandler{
		repo:        repo,
		factory:     factory,
		vault:       vault,
		queueClient: queueClient,
		logger:      logger,
	}
}

func (h *TokenRefreshHandler) HandleTokenRefresh(ctx context.Context, t *asynq.Task) error {
	var payload queue.TokenRefreshPayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal token refresh payload: %w", err)
	}

	acc, err := h.repo.GetAccountByID(ctx, uuid.Nil, payload.AccountID)
	if err != nil {
		return fmt.Errorf("get account %s: %w", payload.AccountID, err)
	}

	if acc.Status != account.StatusConnected {
		h.logger.Info("account is not connected, skipping token refresh",
			slog.String("account_id", acc.ID.String()),
			slog.String("status", string(acc.Status)),
		)
		return nil
	}

	if len(acc.RefreshTokenEnc) == 0 {
		h.logger.Warn("account has no refresh token to refresh", slog.String("account_id", acc.ID.String()))
		return nil
	}

	pub, err := h.factory.Get(acc.Platform)
	if err != nil {
		return fmt.Errorf("get publisher for %s: %w", acc.Platform, err)
	}

	refreshToken, err := h.vault.Decrypt(acc.RefreshTokenEnc)
	if err != nil {
		return fmt.Errorf("decrypt refresh token: %w", err)
	}

	res, err := pub.RefreshToken(ctx, refreshToken)
	if err != nil {
		h.logger.Error("failed to refresh oauth token",
			slog.String("account_id", acc.ID.String()),
			slog.String("platform", string(acc.Platform)),
			slog.String("error", err.Error()),
		)
		// Mark account as EXPIRED if refresh rejected
		_ = h.repo.UpdateStatus(ctx, acc.ID, account.StatusExpired)
		return fmt.Errorf("refresh token api: %w", err)
	}

	newAccessEnc, err := h.vault.Encrypt(res.AccessToken)
	if err != nil {
		return fmt.Errorf("encrypt new access token: %w", err)
	}

	newRefreshEnc := acc.RefreshTokenEnc
	if res.RefreshToken != "" {
		newRefreshEnc, err = h.vault.Encrypt(res.RefreshToken)
		if err != nil {
			return fmt.Errorf("encrypt new refresh token: %w", err)
		}
	}

	expiresAt := time.Now().Add(res.ExpiresIn)
	if err := h.repo.UpdateTokens(ctx, acc.ID, newAccessEnc, newRefreshEnc, &expiresAt); err != nil {
		return fmt.Errorf("update tokens in db: %w", err)
	}

	h.logger.Info("successfully refreshed oauth token",
		slog.String("account_id", acc.ID.String()),
		slog.String("platform", string(acc.Platform)),
		slog.Time("expires_at", expiresAt),
	)

	return nil
}

// SweepExpiringAccounts identifies accounts expiring in the next 10 minutes and schedules refreshes.
func (h *TokenRefreshHandler) SweepExpiringAccounts(ctx context.Context) (int, error) {
	threshold := time.Now().Add(10 * time.Minute)
	accounts, err := h.repo.ListExpiringAccounts(ctx, threshold, 50)
	if err != nil {
		return 0, fmt.Errorf("list expiring accounts: %w", err)
	}

	count := 0
	for _, acc := range accounts {
		if _, err := h.queueClient.EnqueueTokenRefresh(ctx, acc.ID); err == nil {
			count++
		}
	}

	return count, nil
}

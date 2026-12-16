package http

import (
	"context"
	"errors"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/middleware"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/response"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

type AccountStore interface {
	ListAccounts(ctx context.Context, workspaceID uuid.UUID, platform *account.Platform) ([]account.SocialAccount, error)
	GetAccountByID(ctx context.Context, workspaceID, id uuid.UUID) (*account.SocialAccount, error)
	DeleteAccount(ctx context.Context, workspaceID, id uuid.UUID) error
}

type AccountHandler struct {
	repo AccountStore
}

func NewAccountHandler(repo AccountStore) *AccountHandler {
	return &AccountHandler{repo: repo}
}

type SocialAccountDTO struct {
	ID                uuid.UUID             `json:"id"`
	WorkspaceID       uuid.UUID             `json:"workspace_id"`
	Platform          account.Platform      `json:"platform"`
	PlatformAccountID string                `json:"platform_account_id"`
	AccountName       string                `json:"account_name"`
	AvatarURL         *string               `json:"avatar_url"`
	Status            account.AccountStatus `json:"status"`
	TokenExpiresAt    *time.Time            `json:"token_expires_at"`
	CreatedAt         time.Time             `json:"created_at"`
	UpdatedAt         time.Time             `json:"updated_at"`
}

func toAccountDTO(acc *account.SocialAccount) SocialAccountDTO {
	return SocialAccountDTO{
		ID:                acc.ID,
		WorkspaceID:       acc.WorkspaceID,
		Platform:          acc.Platform,
		PlatformAccountID: acc.PlatformAccountID,
		AccountName:       acc.AccountName,
		AvatarURL:         acc.AvatarURL,
		Status:            acc.Status,
		TokenExpiresAt:    acc.TokenExpiresAt,
		CreatedAt:         acc.CreatedAt,
		UpdatedAt:         acc.UpdatedAt,
	}
}

func (h *AccountHandler) ListAccounts(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}

	var platformPtr *account.Platform
	platformQuery := c.Query("platform")
	if platformQuery != "" {
		p, err := account.ParsePlatform(platformQuery)
		if err != nil {
			return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid platform filter")
		}
		platformPtr = &p
	}

	accounts, err := h.repo.ListAccounts(c.Context(), wsID, platformPtr)
	if err != nil {
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}

	dtos := make([]SocialAccountDTO, 0, len(accounts))
	for i := range accounts {
		dtos = append(dtos, toAccountDTO(&accounts[i]))
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": dtos,
	})
}

func (h *AccountHandler) GetAccount(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}

	idParam := c.Params("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid account id")
	}

	acc, err := h.repo.GetAccountByID(c.Context(), wsID, id)
	if err != nil {
		if errors.Is(err, account.ErrAccountNotFound) {
			return response.JSONError(c, fiber.StatusNotFound, "NOT_FOUND", "social account not found")
		}
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": toAccountDTO(acc),
	})
}

func (h *AccountHandler) DeleteAccount(c *fiber.Ctx) error {
	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}

	idParam := c.Params("id")
	id, err := uuid.Parse(idParam)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "invalid account id")
	}

	if err := h.repo.DeleteAccount(c.Context(), wsID, id); err != nil {
		if errors.Is(err, account.ErrAccountNotFound) {
			return response.JSONError(c, fiber.StatusNotFound, "NOT_FOUND", "social account not found")
		}
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", err.Error())
	}

	return c.SendStatus(fiber.StatusNoContent)
}

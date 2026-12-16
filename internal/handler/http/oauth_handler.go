package http

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/middleware"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/response"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

type OAuthAccountRepo interface {
	SaveOAuthState(ctx context.Context, state *account.OAuthState) error
	GetAndConsumeOAuthState(ctx context.Context, stateToken string) (*account.OAuthState, error)
	SaveAccount(ctx context.Context, acc *account.SocialAccount) error
}

type OAuthHandler struct {
	repo       OAuthAccountRepo
	factory    *publisher.Factory
	vault      *crypto.Vault
	publicBase string
}

func NewOAuthHandler(repo OAuthAccountRepo, factory *publisher.Factory, vault *crypto.Vault, publicBase string) *OAuthHandler {
	return &OAuthHandler{
		repo:       repo,
		factory:    factory,
		vault:      vault,
		publicBase: strings.TrimRight(publicBase, "/"),
	}
}

func mapPlatformParam(p string) (account.Platform, error) {
	upper := strings.ToUpper(strings.TrimSpace(p))
	switch upper {
	case "YOUTUBE":
		return account.PlatformYouTube, nil
	case "META", "FACEBOOK":
		return account.PlatformFacebook, nil
	case "INSTAGRAM":
		return account.PlatformInstagram, nil
	case "TIKTOK":
		return account.PlatformTikTok, nil
	default:
		return "", fmt.Errorf("unsupported platform: %s", p)
	}
}

func (h *OAuthHandler) GenerateAuthURL(c *fiber.Ctx) error {
	platformStr := c.Params("platform")
	platform, err := mapPlatformParam(platformStr)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", err.Error())
	}

	wsID := middleware.WorkspaceID(c)
	if wsID == uuid.Nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "workspace context required")
	}

	pub, err := h.factory.Get(platform)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "UNSUPPORTED_PLATFORM", err.Error())
	}

	// Generate random CSRF state token
	stateBytes := make([]byte, 24)
	if _, err := rand.Read(stateBytes); err != nil {
		return response.JSONError(c, fiber.StatusInternalServerError, "INTERNAL_ERROR", "failed to generate csrf state")
	}
	stateToken := hex.EncodeToString(stateBytes)

	redirectURL := c.Query("redirect_url")
	oauthState := &account.OAuthState{
		ID:          uuid.New(),
		WorkspaceID: wsID,
		Platform:    platform,
		StateToken:  stateToken,
		RedirectURL: redirectURL,
		ExpiresAt:   time.Now().Add(10 * time.Minute),
		CreatedAt:   time.Now(),
	}

	if err := h.repo.SaveOAuthState(c.Context(), oauthState); err != nil {
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", fmt.Sprintf("failed to save oauth state: %s", err))
	}

	// Public callback URL of service-distribution
	callbackURL := fmt.Sprintf("%s/v1/oauth/%s/callback", h.publicBase, strings.ToLower(platformStr))
	authURL, err := pub.GetAuthURL(stateToken, callbackURL)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "OAUTH_INIT_ERROR", err.Error())
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": fiber.Map{
			"auth_url": authURL,
			"state":    stateToken,
		},
	})
}

func (h *OAuthHandler) HandleCallback(c *fiber.Ctx) error {
	platformStr := c.Params("platform")
	platform, err := mapPlatformParam(platformStr)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", err.Error())
	}

	errParam := c.Query("error")
	if errParam != "" {
		errDesc := c.Query("error_description", errParam)
		return response.JSONError(c, fiber.StatusBadRequest, "OAUTH_DENIED", errDesc)
	}

	code := c.Query("code")
	stateToken := c.Query("state")
	if code == "" || stateToken == "" {
		return response.JSONError(c, fiber.StatusBadRequest, "VALIDATION_ERROR", "missing code or state in callback")
	}

	// Consume and validate state token (CSRF protection)
	state, err := h.repo.GetAndConsumeOAuthState(c.Context(), stateToken)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "INVALID_STATE", "oauth state token invalid or expired")
	}

	pub, err := h.factory.Get(platform)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "UNSUPPORTED_PLATFORM", err.Error())
	}

	callbackURL := fmt.Sprintf("%s/v1/oauth/%s/callback", h.publicBase, strings.ToLower(platformStr))
	tokenRes, err := pub.ExchangeCode(c.Context(), code, callbackURL)
	if err != nil {
		return response.JSONError(c, fiber.StatusBadRequest, "TOKEN_EXCHANGE_ERROR", err.Error())
	}

	// Encrypt tokens
	encAccess, err := h.vault.Encrypt(tokenRes.AccessToken)
	if err != nil {
		return response.JSONError(c, fiber.StatusInternalServerError, "ENCRYPTION_ERROR", "failed to encrypt access token")
	}

	var encRefresh []byte
	if tokenRes.RefreshToken != "" {
		encRefresh, err = h.vault.Encrypt(tokenRes.RefreshToken)
		if err != nil {
			return response.JSONError(c, fiber.StatusInternalServerError, "ENCRYPTION_ERROR", "failed to encrypt refresh token")
		}
	}

	var expiresAt *time.Time
	if tokenRes.ExpiresIn > 0 {
		exp := time.Now().Add(tokenRes.ExpiresIn)
		expiresAt = &exp
	}

	socialAcc := &account.SocialAccount{
		ID:                uuid.New(),
		WorkspaceID:       state.WorkspaceID,
		Platform:          platform,
		PlatformAccountID: tokenRes.PlatformAccountID,
		AccountName:       tokenRes.AccountName,
		AvatarURL:         tokenRes.AvatarURL,
		AccessTokenEnc:    encAccess,
		RefreshTokenEnc:   encRefresh,
		TokenExpiresAt:    expiresAt,
		Scopes:            tokenRes.Scopes,
		Status:            account.StatusConnected,
		CreatedAt:         time.Now(),
		UpdatedAt:         time.Now(),
	}

	if err := h.repo.SaveAccount(c.Context(), socialAcc); err != nil {
		return response.JSONError(c, fiber.StatusInternalServerError, "DATABASE_ERROR", fmt.Sprintf("failed to save account: %s", err))
	}

	// Redirect back to frontend if requested
	if state.RedirectURL != "" {
		targetRedirect := state.RedirectURL
		delimiter := "?"
		if strings.Contains(targetRedirect, "?") {
			delimiter = "&"
		}
		targetRedirect = fmt.Sprintf("%s%sstatus=success&platform=%s&account=%s",
			targetRedirect,
			delimiter,
			url.QueryEscape(string(platform)),
			url.QueryEscape(tokenRes.AccountName),
		)
		return c.Redirect(targetRedirect, fiber.StatusFound)
	}

	return response.JSONSuccess(c, fiber.StatusOK, fiber.Map{
		"data": fiber.Map{
			"status":       "connected",
			"platform":     platform,
			"account_id":   socialAcc.ID,
			"account_name": socialAcc.AccountName,
		},
	})
}

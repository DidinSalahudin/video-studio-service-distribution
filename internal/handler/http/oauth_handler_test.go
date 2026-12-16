package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	domainpub "github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
	internalhttp "github.com/DidinSalahudin/service-distribution/internal/handler/http"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/middleware"
	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockOAuthRepo struct {
	states   map[string]*account.OAuthState
	accounts map[uuid.UUID]*account.SocialAccount
}

func (m *mockOAuthRepo) SaveOAuthState(ctx context.Context, state *account.OAuthState) error {
	m.states[state.StateToken] = state
	return nil
}

func (m *mockOAuthRepo) GetAndConsumeOAuthState(ctx context.Context, stateToken string) (*account.OAuthState, error) {
	s, ok := m.states[stateToken]
	if !ok {
		return nil, account.ErrOAuthStateNotFound
	}
	delete(m.states, stateToken)
	return s, nil
}

func (m *mockOAuthRepo) SaveAccount(ctx context.Context, acc *account.SocialAccount) error {
	m.accounts[acc.ID] = acc
	return nil
}

type mockPublisherAdapter struct {
	platform account.Platform
}

func (m *mockPublisherAdapter) Platform() account.Platform { return m.platform }
func (m *mockPublisherAdapter) GetAuthURL(state, redir string) (string, error) {
	return "https://accounts.google.com/o/oauth2/v2/auth?state=" + state, nil
}
func (m *mockPublisherAdapter) ExchangeCode(ctx context.Context, code, redir string) (*domainpub.TokenResult, error) {
	return &domainpub.TokenResult{
		AccessToken:       "ya29.exchanged-token",
		RefreshToken:      "1//refresh-token",
		ExpiresIn:         time.Hour,
		PlatformAccountID: "UC1234567890",
		AccountName:       "Studio Official",
	}, nil
}
func (m *mockPublisherAdapter) RefreshToken(ctx context.Context, refreshToken string) (*domainpub.TokenResult, error) {
	return nil, nil
}
func (m *mockPublisherAdapter) PublishVideo(ctx context.Context, req domainpub.PublishVideoRequest) (*domainpub.PublishVideoResult, error) {
	return nil, nil
}

func generateJWT(secret string, wsID uuid.UUID) string {
	claims := middleware.JWTClaims{
		UserID:      uuid.New(),
		WorkspaceID: wsID,
		Email:       "test@studio.com",
		Role:        "admin",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	s, _ := t.SignedString([]byte(secret))
	return s
}

func TestOAuthHandler(t *testing.T) {
	jwtSecret := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	vault, err := crypto.NewVault(jwtSecret)
	require.NoError(t, err)

	wsID := uuid.New()
	token := generateJWT(jwtSecret, wsID)

	repo := &mockOAuthRepo{
		states:   make(map[string]*account.OAuthState),
		accounts: make(map[uuid.UUID]*account.SocialAccount),
	}
	mockPub := &mockPublisherAdapter{platform: account.PlatformYouTube}
	factory := publisher.NewFactory(mockPub)

	handler := internalhttp.NewOAuthHandler(repo, factory, vault, "http://localhost:8082")

	app := fiber.New()
	api := app.Group("/api/v1")
	api.Use(middleware.NewAuthMiddleware(jwtSecret))
	api.Get("/oauth/:platform/auth-url", handler.GenerateAuthURL)
	api.Get("/oauth/:platform/callback", handler.HandleCallback)

	t.Run("generate auth url for youtube", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/oauth/youtube/auth-url?redirect_url=http://localhost:3000/accounts", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var res struct {
			Data struct {
				AuthURL string `json:"auth_url"`
				State   string `json:"state"`
			} `json:"data"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&res))
		assert.Contains(t, res.Data.AuthURL, "accounts.google.com")
		assert.NotEmpty(t, res.Data.State)
		assert.Contains(t, repo.states, res.Data.State)
	})

	t.Run("callback handles code exchange and saves account", func(t *testing.T) {
		stateToken := "csrf-token-12345"
		repo.states[stateToken] = &account.OAuthState{
			WorkspaceID: wsID,
			Platform:    account.PlatformYouTube,
			StateToken:  stateToken,
			RedirectURL: "http://localhost:3000/accounts",
			ExpiresAt:   time.Now().Add(10 * time.Minute),
		}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/oauth/youtube/callback?code=mock_code&state="+stateToken, nil)
		resp, err := app.Test(req)
		require.NoError(t, err)

		// Should redirect to frontend RedirectURL
		assert.Equal(t, http.StatusFound, resp.StatusCode)
		loc := resp.Header.Get("Location")
		assert.Contains(t, loc, "http://localhost:3000/accounts?status=success")
		assert.Equal(t, 1, len(repo.accounts))
	})
}

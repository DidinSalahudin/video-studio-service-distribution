package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	internalhttp "github.com/DidinSalahudin/service-distribution/internal/handler/http"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/middleware"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockAccountStore struct {
	accounts map[uuid.UUID]*account.SocialAccount
}

func (m *mockAccountStore) ListAccounts(ctx context.Context, wsID uuid.UUID, p *account.Platform) ([]account.SocialAccount, error) {
	var list []account.SocialAccount
	for _, acc := range m.accounts {
		if acc.WorkspaceID == wsID {
			if p == nil || acc.Platform == *p {
				list = append(list, *acc)
			}
		}
	}
	return list, nil
}

func (m *mockAccountStore) GetAccountByID(ctx context.Context, wsID, id uuid.UUID) (*account.SocialAccount, error) {
	acc, ok := m.accounts[id]
	if !ok || acc.WorkspaceID != wsID {
		return nil, account.ErrAccountNotFound
	}
	return acc, nil
}

func (m *mockAccountStore) DeleteAccount(ctx context.Context, wsID, id uuid.UUID) error {
	acc, ok := m.accounts[id]
	if !ok || acc.WorkspaceID != wsID {
		return account.ErrAccountNotFound
	}
	delete(m.accounts, id)
	return nil
}

func TestAccountHandler(t *testing.T) {
	jwtSecret := "test-secret-at-least-32-bytes-long!"
	wsID := uuid.New()
	token := generateJWT(jwtSecret, wsID)

	accID := uuid.New()
	store := &mockAccountStore{
		accounts: map[uuid.UUID]*account.SocialAccount{
			accID: {
				ID:                accID,
				WorkspaceID:       wsID,
				Platform:          account.PlatformYouTube,
				PlatformAccountID: "UC123",
				AccountName:       "Channel One",
				Status:            account.StatusConnected,
				CreatedAt:         time.Now(),
				UpdatedAt:         time.Now(),
			},
		},
	}

	handler := internalhttp.NewAccountHandler(store)

	app := fiber.New()
	api := app.Group("/api/v1")
	api.Use(middleware.NewAuthMiddleware(jwtSecret))
	api.Get("/accounts", handler.ListAccounts)
	api.Get("/accounts/:id", handler.GetAccount)
	api.Delete("/accounts/:id", handler.DeleteAccount)

	t.Run("list accounts returns data array", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var res struct {
			Data []internalhttp.SocialAccountDTO `json:"data"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&res))
		assert.Equal(t, 1, len(res.Data))
		assert.Equal(t, "Channel One", res.Data[0].AccountName)
	})

	t.Run("get account by id", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/"+accID.String(), nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("delete account returns 204", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/accounts/"+accID.String(), nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusNoContent, resp.StatusCode)
		assert.Equal(t, 0, len(store.accounts))
	})
}

package worker_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/queue"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/handler/worker"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockTokenRefreshRepo struct {
	acc             *account.SocialAccount
	updatedStatus   account.AccountStatus
	expiringAccounts []account.SocialAccount
}

func (m *mockTokenRefreshRepo) GetAccountByID(ctx context.Context, wsID, id uuid.UUID) (*account.SocialAccount, error) {
	if m.acc == nil || m.acc.ID != id {
		return nil, account.ErrAccountNotFound
	}
	return m.acc, nil
}

func (m *mockTokenRefreshRepo) ListExpiringAccounts(ctx context.Context, before time.Time, limit int) ([]account.SocialAccount, error) {
	return m.expiringAccounts, nil
}

func (m *mockTokenRefreshRepo) UpdateTokens(ctx context.Context, id uuid.UUID, accessEnc, refreshEnc []byte, expiresAt *time.Time) error {
	if m.acc != nil && m.acc.ID == id {
		m.acc.AccessTokenEnc = accessEnc
		m.acc.RefreshTokenEnc = refreshEnc
		m.acc.TokenExpiresAt = expiresAt
	}
	return nil
}

func (m *mockTokenRefreshRepo) UpdateStatus(ctx context.Context, id uuid.UUID, status account.AccountStatus) error {
	m.updatedStatus = status
	if m.acc != nil && m.acc.ID == id {
		m.acc.Status = status
	}
	return nil
}

func TestTokenRefreshHandler_HandleTokenRefresh(t *testing.T) {
	ctx := context.Background()
	vaultKey := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	vault, err := crypto.NewVault(vaultKey)
	require.NoError(t, err)

	encRefresh, err := vault.Encrypt("refresh-token-val")
	require.NoError(t, err)

	accID := uuid.New()
	mockAcc := &account.SocialAccount{
		ID:               accID,
		Platform:         account.PlatformYouTube,
		RefreshTokenEnc:  encRefresh,
		Status:           account.StatusConnected,
	}

	repo := &mockTokenRefreshRepo{acc: mockAcc}
	mockPub := &mockPublisher{platform: account.PlatformYouTube}
	factory := publisher.NewFactory(mockPub)

	handler := worker.NewTokenRefreshHandler(repo, factory, vault, nil, nil)

	payload, _ := json.Marshal(queue.TokenRefreshPayload{AccountID: accID})
	task := asynq.NewTask(queue.TypeTokenRefresh, payload)

	err = handler.HandleTokenRefresh(ctx, task)
	require.NoError(t, err)

	// Decrypt updated token to verify
	decryptedNewAccess, err := vault.Decrypt(mockAcc.AccessTokenEnc)
	require.NoError(t, err)
	assert.Equal(t, "refreshed-token", decryptedNewAccess)
	assert.NotNil(t, mockAcc.TokenExpiresAt)
}

package integration_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/postgres"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func getDBURL() string {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgres://clipuser:clippass@localhost:15432/distribution_db?sslmode=disable"
	}
	return url
}

func TestPostgres_RepositoriesLive(t *testing.T) {
	ctx := context.Background()
	pool, err := postgres.NewConnection(ctx, getDBURL())
	if err != nil {
		t.Skipf("Skipping live database test: cannot connect to Postgres: %v", err)
		return
	}
	defer pool.Close()

	accountRepo := postgres.NewAccountRepository(pool)
	pubRepo := postgres.NewPublicationRepository(pool)

	wsID := uuid.New()
	clipID := uuid.New()
	masterKey := make([]byte, 32)
	copy(masterKey, []byte("01234567890123456789012345678901"))

	// 1. Test Social Account Repo
	t.Run("Social Account CRUD", func(t *testing.T) {
		tokenPlain := "fake-access-token-live-test"
		encToken, err := crypto.EncryptAESGCM(tokenPlain, masterKey)
		require.NoError(t, err)

		expires := time.Now().Add(1 * time.Hour)
		acc := &account.SocialAccount{
			WorkspaceID:       wsID,
			Platform:          account.PlatformYouTube,
			PlatformAccountID: "UC_live_test_" + uuid.NewString()[:8],
			AccountName:       "Test Creator Channel",
			AccessTokenEnc:    encToken,
			TokenExpiresAt:    &expires,
			Scopes:            []string{"https://www.googleapis.com/auth/youtube.upload"},
			Status:            account.StatusConnected,
		}

		err = accountRepo.SaveAccount(ctx, acc)
		require.NoError(t, err)
		assert.NotEqual(t, uuid.Nil, acc.ID)

		// Get by ID
		fetched, err := accountRepo.GetAccountByID(ctx, wsID, acc.ID)
		require.NoError(t, err)
		assert.Equal(t, acc.AccountName, fetched.AccountName)
		assert.Equal(t, account.PlatformYouTube, fetched.Platform)

		// Decrypt token
		decrypted, err := crypto.DecryptAESGCM(fetched.AccessTokenEnc, masterKey)
		require.NoError(t, err)
		assert.Equal(t, tokenPlain, decrypted)

		// List accounts
		list, err := accountRepo.ListAccounts(ctx, wsID, nil)
		require.NoError(t, err)
		assert.Len(t, list, 1)

		// 2. Test Publication CRUD with Target & Logs
		t.Run("Publication CRUD and Flow", func(t *testing.T) {
			pub := &publication.Publication{
				WorkspaceID: wsID,
				ClipID:      clipID,
				Title:       "Live Test Vertical Short",
				Description: "Testing publication pipeline",
				Hashtags:    []string{"live", "test"},
				Status:      publication.StatusDraft,
			}

			targets := []publication.PublicationTarget{
				{
					SocialAccountID: acc.ID,
					Platform:        account.PlatformYouTube,
					PlatformSpecificConfig: map[string]interface{}{
						"privacy": "private",
					},
					Status: publication.TargetPending,
				},
			}

			err := pubRepo.CreatePublication(ctx, pub, targets)
			require.NoError(t, err)
			assert.NotEqual(t, uuid.Nil, pub.ID)

			// Fetch Detail
			fetchedPub, fetchedTargets, _, err := pubRepo.GetPublicationDetail(ctx, wsID, pub.ID)
			require.NoError(t, err)
			assert.Equal(t, pub.Title, fetchedPub.Title)
			require.Len(t, fetchedTargets, 1)

			targetID := fetchedTargets[0].ID

			// Update target status to PUBLISHED
			postID := "youtube_video_id_999"
			postURL := "https://youtube.com/shorts/youtube_video_id_999"
			err = pubRepo.UpdateTargetStatus(ctx, targetID, publication.TargetPublished, &postID, &postURL, nil)
			require.NoError(t, err)

			// Append log
			logEntry := &publication.PublicationLog{
				PublicationTargetID: targetID,
				Level:               publication.LogInfo,
				Message:             "Upload finished successfully",
				Metadata:            map[string]interface{}{"status_code": 200},
			}
			err = pubRepo.AppendLog(ctx, logEntry)
			require.NoError(t, err)

			// Verify logs
			logs, err := pubRepo.ListLogsByTarget(ctx, targetID)
			require.NoError(t, err)
			require.Len(t, logs, 1)
			assert.Equal(t, "Upload finished successfully", logs[0].Message)

			// Clean up publication
			err = pubRepo.DeletePublication(ctx, wsID, pub.ID)
			require.NoError(t, err)
		})

		// Clean up account
		err = accountRepo.DeleteAccount(ctx, wsID, acc.ID)
		require.NoError(t, err)
	})

	// 3. Test OAuth State
	t.Run("OAuth State Management", func(t *testing.T) {
		stateToken := "live_test_csrf_token_" + uuid.NewString()
		state := &account.OAuthState{
			WorkspaceID: wsID,
			Platform:    account.PlatformYouTube,
			StateToken:  stateToken,
			RedirectURL: "http://localhost:3000/accounts",
			ExpiresAt:   time.Now().Add(10 * time.Minute),
		}

		err := accountRepo.SaveOAuthState(ctx, state)
		require.NoError(t, err)

		consumed, err := accountRepo.GetAndConsumeOAuthState(ctx, stateToken)
		require.NoError(t, err)
		assert.Equal(t, state.RedirectURL, consumed.RedirectURL)

		// Consuming second time should fail
		_, err = accountRepo.GetAndConsumeOAuthState(ctx, stateToken)
		assert.ErrorIs(t, err, account.ErrOAuthStateNotFound)
	})
}
